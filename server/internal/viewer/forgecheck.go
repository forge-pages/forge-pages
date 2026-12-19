package viewer

import (
	"context"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// verdict is the outcome of a viewer's forge access check.
type verdict int

const (
	allowed     verdict = iota
	denied              // definitive: no explicit read access (403)
	reauth              // the sign-in's credentials are invalid or expired: sign in again
	unavailable         // the forge couldn't be asked (503, never stale authorization)
)

func (v verdict) String() string {
	return [...]string{"allowed", "denied", "reauth", "unavailable"}[v]
}

// checkAccess asks whether a viewer's forge sign-in has explicit read access to a project's
// repository (spec 11.3). Only the selected identity on the project's own forge counts. Definitive
// answers are reused for at most CheckTTL per forge, repository and user; errors never are.
func (v *Service) checkAccess(ctx context.Context, ident db.ViewerIdentity, p db.Project) verdict {
	if ident.Forge != p.Forge {
		return denied
	}
	key := checkKey{forge: p.Forge, repo: p.ForgeRepoID, user: ident.ForgeUserID}
	if ok, hit := v.checks.Get(key); hit {
		if ok {
			return allowed
		}
		return denied
	}
	f, ok := v.Forges[p.Forge]
	if !ok {
		v.Log.Warn("viewer access check: forge not configured", "forge", p.Forge)
		return unavailable
	}
	token, vd := v.identityToken(ctx, f, ident)
	if vd != allowed {
		return vd
	}
	repo, err := f.RepoAccess(ctx, token, forge.User{ID: ident.ForgeUserID, Username: ident.Username}, p.ForgeRepoID)
	switch {
	case errors.Is(err, forge.ErrNotFound):
		v.checks.Set(key, false)
		return denied
	case errors.Is(err, forge.ErrUnauthorized):
		return reauth
	case err != nil:
		if ctx.Err() == nil {
			v.Log.Warn("viewer access check failed", "forge", p.Forge, "project", p.Name, "err", err)
		}
		return unavailable
	}
	ok = repo.ID == p.ForgeRepoID && repo.ExplicitRead
	v.checks.Set(key, ok)
	if ok {
		return allowed
	}
	return denied
}

// identityToken returns a usable access token of a viewer sign-in, refreshing and storing it when it
// is about to expire.
func (v *Service) identityToken(ctx context.Context, f forge.Forge, ident db.ViewerIdentity) (string, verdict) {
	access, err := v.Box.Open(ident.AccessToken)
	if err != nil || access == "" {
		return "", reauth
	}
	if ident.TokenExpiry == nil || time.Unix(*ident.TokenExpiry, 0).After(v.Now().Add(time.Minute)) {
		return access, allowed
	}
	refresh, err := v.Box.Open(ident.RefreshToken)
	if err != nil || refresh == "" {
		return "", reauth
	}
	tok := &oauth2.Token{AccessToken: access, RefreshToken: refresh, Expiry: v.Now().Add(-time.Second)}
	octx := context.WithValue(ctx, oauth2.HTTPClient, v.HTTPClient)
	fresh, err := f.OAuthConfig(v.Cfg.OAuthCallbackURL(f.Host())).TokenSource(octx, tok).Token()
	if err != nil {
		if refreshRejected(err) {
			return "", reauth
		}
		if ctx.Err() == nil {
			v.Log.Warn("refreshing a viewer token failed", "forge", ident.Forge, "err", err)
		}
		return "", unavailable
	}
	var expiry *int64
	if !fresh.Expiry.IsZero() {
		expiry = store.Ptr(fresh.Expiry.Unix())
	}
	if err := v.Store.UpdateViewerIdentityTokens(ctx, db.UpdateViewerIdentityTokensParams{
		AccessToken: v.Box.Seal(fresh.AccessToken), RefreshToken: v.Box.Seal(fresh.RefreshToken), TokenExpiry: expiry, ID: ident.ID,
	}); err != nil {
		v.Log.Warn("storing a refreshed viewer token", "err", err)
	}
	return fresh.AccessToken, allowed
}

// refreshRejected reports whether the forge definitively rejected a refresh token, so the viewer
// must sign in again. Server errors, rate limits and transport failures are transient.
func refreshRejected(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) {
		return false
	}
	switch re.ErrorCode {
	case "temporarily_unavailable", "server_error", "slow_down":
		return false
	}
	if re.Response != nil && (re.Response.StatusCode >= 500 || re.Response.StatusCode == http.StatusTooManyRequests) {
		return false
	}
	return true
}
