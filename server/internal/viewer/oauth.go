package viewer

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// IsCallback reports whether an OAuth callback belongs to a viewer sign-in rather than a CLI login.
func IsCallback(r *http.Request) bool { return isViewerState(r.URL.Query().Get("state")) }

// HandleCallback finishes a viewer's forge sign-in on /auth/{forge}/callback. The state is single
// use, bound to the browser that started it, the forge and the transaction. The viewer returns to
// the sign-in page, which then completes the transaction.
func (v *Service) HandleCallback(w http.ResponseWriter, r *http.Request) {
	setNoStore(w.Header())
	ctx := r.Context()
	q := r.URL.Query()
	back := func(tx, code string) {
		u := v.Cfg.PublicURL + apitypes.ViewerUIPath
		vals := url.Values{}
		if tx != "" {
			vals.Set("tx", tx)
		}
		if code != "" {
			vals.Set("error", code)
		}
		if len(vals) > 0 {
			u += "?" + vals.Encode()
		}
		http.Redirect(w, r, u, http.StatusSeeOther)
	}
	state := q.Get("state")
	if !isViewerState(state) || len(state) > 64 {
		back("", "oauth_failed")
		return
	}
	stateHash := secretbox.Hash(state)
	tx, err := v.Store.GetViewerTransactionByState(ctx, db.GetViewerTransactionByStateParams{OauthState: &stateHash, Now: v.Now().Unix()})
	if err != nil {
		if !store.IsNotFound(err) {
			v.Log.Error("loading a viewer sign-in", "err", err)
		}
		back("", "oauth_failed")
		return
	}
	// Single use: whatever happens next, the state is spent.
	if n, err := v.Store.ClearViewerTransactionOAuth(ctx, db.ClearViewerTransactionOAuthParams{ID: tx.ID, OauthState: &stateHash}); err != nil || n == 0 {
		back("", "oauth_failed")
		return
	}
	public, err := v.Box.Open(tx.OauthReturn)
	if err != nil || !publicID.MatchString(public) {
		back("", "oauth_failed")
		return
	}
	browser, ok := v.cookie(r, browserCookie)
	if !ok || tx.BrowserHash == nil || secretbox.Hash(browser) != *tx.BrowserHash {
		v.Log.Warn("viewer sign-in returned to another browser")
		back("", "oauth_failed")
		return
	}
	p, err := v.Store.GetProject(ctx, tx.ProjectID)
	if err != nil || !strings.EqualFold(r.PathValue("forge"), p.Forge) {
		back(public, "oauth_failed")
		return
	}
	if e := q.Get("error"); e != "" {
		v.Log.Info("viewer sign-in declined on the forge", "forge", p.Forge)
		back(public, "oauth_denied")
		return
	}
	f, ok := v.Forges[p.Forge]
	if !ok || tx.PkceVerifier == nil {
		back(public, "oauth_failed")
		return
	}
	octx := context.WithValue(ctx, oauth2.HTTPClient, v.HTTPClient)
	tok, err := f.OAuthConfig(v.Cfg.OAuthCallbackURL(f.Host())).Exchange(octx, q.Get("code"), oauth2.VerifierOption(*tx.PkceVerifier))
	if err != nil {
		v.Log.Warn("viewer sign-in: exchanging the code failed", "forge", p.Forge, "err", err)
		back(public, "oauth_failed")
		return
	}
	user, err := f.CurrentUser(ctx, tok.AccessToken)
	if err != nil {
		v.Log.Warn("viewer sign-in: reading the forge user failed", "forge", p.Forge, "err", err)
		back(public, "oauth_failed")
		return
	}
	policy, err := v.Access.Environment(ctx, v.Store.Queries, p.ID, int(tx.PreviewNumber))
	if err != nil {
		v.Log.Error("resolving access policy", "err", err)
		back(public, "oauth_failed")
		return
	}
	now := v.Now()
	var expiry *int64
	if !tok.Expiry.IsZero() {
		expiry = store.Ptr(tok.Expiry.Unix())
	}
	err = v.Store.Tx(ctx, func(q *db.Queries) error {
		b, err := v.storeBrowser(ctx, q, browser)
		if err != nil {
			return err
		}
		// A new sign-in replaces the browser's previous one on this forge, with its local sessions.
		if err := q.DeleteViewerIdentity(ctx, db.DeleteViewerIdentityParams{BrowserID: b.ID, Forge: p.Forge}); err != nil {
			return err
		}
		if _, err := q.CreateViewerIdentity(ctx, db.CreateViewerIdentityParams{
			BrowserID: b.ID, Forge: p.Forge, ForgeUserID: user.ID, Username: user.Username,
			AccessToken: v.Box.Seal(tok.AccessToken), RefreshToken: v.Box.Seal(tok.RefreshToken), TokenExpiry: expiry,
			CreatedAt: now.Unix(), ExpiresAt: now.Add(v.Cfg.Access.Sessions.OAuth.D()).Unix(),
		}); err != nil {
			return err
		}
		// Picking an account resumes automatic sign-in after a policy logout.
		return q.DeleteViewerPolicyLogout(ctx, db.DeleteViewerPolicyLogoutParams{BrowserID: b.ID, PolicyKey: policy.Key(p.StableID)})
	})
	if err != nil {
		v.Log.Error("storing a viewer sign-in", "err", err)
		back(public, "oauth_failed")
		return
	}
	v.Log.Info("viewer signed in", "forge", p.Forge, "user", user.Username)
	back(public, "")
}
