// Package creds hands out the forge OAuth tokens of the identities accounts have linked,
// refreshing (and persisting) them as needed, and asks the forge something with each of an
// account's identities, combining the answers (an account may link several users of one forge).
package creds

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/errs"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// ErrNoForgeIdentity marks the error for an account without any identity on a forge.
var ErrNoForgeIdentity = errors.New("no linked identity on the forge")

// Service hands out forge tokens.
type Service struct {
	Log        *slog.Logger
	Store      *store.Store
	Cfg        *config.Server
	Forges     forge.Registry
	Box        *secretbox.Box
	HTTPClient *http.Client // for token refreshes
	Now        func() time.Time

	refreshes singleflight.Group
}

// refreshTimeout bounds one token refresh, which outlives the request that started it.
const refreshTimeout = 30 * time.Second

// Cred is a usable forge token of one linked identity.
type Cred struct {
	Token      string
	User       forge.User
	IdentityID int64
}

// Forge returns a configured forge by host.
func (s *Service) Forge(host string) (forge.Forge, error) {
	f, ok := s.Forges[strings.ToLower(host)]
	if !ok {
		var hosts []string
		for _, f := range s.Cfg.Forges {
			hosts = append(hosts, f.Host)
		}
		return nil, apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host).
			WithHint("Configured forges: %s", strings.Join(hosts, ", "))
	}
	return f, nil
}

// OAuthContext carries the HTTP client for OAuth requests.
func (s *Service) OAuthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, s.HTTPClient)
}

// ForgeTokens returns a valid OAuth token for every identity the account has linked on a forge,
// most recently used first.
//
// Identities whose token is missing or can't be refreshed are skipped, and err reports the first
// such problem, so err may be set alongside usable creds: callers use it as the explanation when
// the remaining identities aren't enough. With no creds, err is always set (ErrNoForgeIdentity
// when nothing is linked on the forge).
func (s *Service) ForgeTokens(ctx context.Context, accountID int64, forgeHost string) (creds []Cred, err error) {
	idents, err := s.Store.ListAccountForgeIdentities(ctx, db.ListAccountForgeIdentitiesParams{AccountID: accountID, Forge: forgeHost})
	if err != nil {
		return nil, err
	}
	if len(idents) == 0 {
		return nil, errs.Tag(apierr.Forbidden("no_forge_identity", "your account has no linked identity on %s", forgeHost).
			WithHint("Link one with: git pages link --forge %s", forgeHost), ErrNoForgeIdentity)
	}
	var first error
	for _, ident := range idents {
		c, err := s.IdentityToken(ctx, ident)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		creds = append(creds, c)
	}
	return creds, first
}

// IdentityToken returns a valid token for one identity, refreshing (and persisting) it if needed.
//
// A refresh token works once. So concurrent calls share one refresh, which starts from what is stored by
// then (ident may be older) and isn't cut short when the request that started it ends.
func (s *Service) IdentityToken(ctx context.Context, ident db.ForgeIdentity) (Cred, error) {
	if c, ok, err := s.storedToken(ident); ok || err != nil {
		return c, err
	}
	v, err, _ := s.refreshes.Do(fmt.Sprintf("%d/%d/%s/%s", ident.ID, ident.AccountID, ident.Forge, ident.ForgeUserID), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()
		now, err := s.Store.GetIdentityByID(ctx, ident.ID)
		if store.IsNotFound(err) || (err == nil && !sameIdentity(now, ident)) {
			return Cred{}, tokenMissing(ident)
		}
		if err != nil {
			return Cred{}, err
		}
		if c, ok, err := s.storedToken(now); ok || err != nil {
			return c, err
		}
		return s.refresh(ctx, now)
	})
	return v.(Cred), err
}

// storedToken returns the identity's stored token; ok is false if it has to be refreshed first.
func (s *Service) storedToken(ident db.ForgeIdentity) (c Cred, ok bool, err error) {
	access, err := s.Box.Open(ident.AccessToken)
	if err != nil {
		return Cred{}, false, err
	}
	if access == "" {
		return Cred{}, false, tokenMissing(ident)
	}
	if ident.TokenExpiry != nil && !time.Unix(*ident.TokenExpiry, 0).After(s.Now().Add(time.Minute)) {
		return Cred{}, false, nil
	}
	return Cred{Token: access, User: forge.User{ID: ident.ForgeUserID, Username: ident.Username}, IdentityID: ident.ID}, true, nil
}

// refresh exchanges the identity's refresh token and stores the result.
func (s *Service) refresh(ctx context.Context, ident db.ForgeIdentity) (Cred, error) {
	forgeHost := ident.Forge
	who := forgeHost + "/" + ident.Username
	refresh, err := s.Box.Open(ident.RefreshToken)
	if err != nil || refresh == "" {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "the token for %s expired", who).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	f, err := s.Forge(forgeHost)
	if err != nil {
		return Cred{}, err
	}
	tok := &oauth2.Token{RefreshToken: refresh, Expiry: time.Unix(1, 0)} // expired for the library's own clock too
	newTok, err := f.OAuthConfig(s.Cfg.OAuthCallbackURL(forgeHost)).TokenSource(s.OAuthContext(ctx), tok).Token()
	if err != nil {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "refreshing the token for %s failed: %v", who, err).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	p := db.UpdateIdentityTokensParams{
		AccessToken: s.Box.Seal(newTok.AccessToken), RefreshToken: s.Box.Seal(newTok.RefreshToken),
		UpdatedAt: s.Now().Unix(), ID: ident.ID, RefreshedFrom: ident.AccessToken,
	}
	if !newTok.Expiry.IsZero() {
		p.TokenExpiry = store.Ptr(newTok.Expiry.Unix())
	}
	stored, err := s.Store.UpdateIdentityTokens(ctx, p)
	if err != nil {
		return Cred{}, err
	}
	if stored == 0 {
		return s.replacedToken(ctx, ident)
	}
	return Cred{Token: newTok.AccessToken, User: forge.User{ID: ident.ForgeUserID, Username: ident.Username}, IdentityID: ident.ID}, nil
}

// replacedToken returns the token that another login or refresh stored while ident's was refreshed. There
// is none when the account signed out everywhere meanwhile.
func (s *Service) replacedToken(ctx context.Context, ident db.ForgeIdentity) (Cred, error) {
	now, err := s.Store.GetIdentityByID(ctx, ident.ID)
	if store.IsNotFound(err) || (err == nil && !sameIdentity(now, ident)) {
		return Cred{}, tokenMissing(ident)
	}
	if err != nil {
		return Cred{}, err
	}
	access, err := s.Box.Open(now.AccessToken)
	if err != nil {
		return Cred{}, err
	}
	if access == "" {
		return Cred{}, tokenMissing(ident)
	}
	return Cred{Token: access, User: forge.User{ID: now.ForgeUserID, Username: now.Username}, IdentityID: now.ID}, nil
}

// sameIdentity reports whether a row read again by ID is still the same identity: the ID of an unlinked
// one may be reused, and another identity's token must never stand in for it.
func sameIdentity(a, b db.ForgeIdentity) bool {
	return a.ID == b.ID && a.AccountID == b.AccountID && a.Forge == b.Forge && a.ForgeUserID == b.ForgeUserID
}

func tokenMissing(ident db.ForgeIdentity) error {
	return apierr.Unauthorized("forge_token_missing", "no stored token for %s/%s", ident.Forge, ident.Username).
		WithHint("Log in again with: git pages login --forge %s", ident.Forge)
}
