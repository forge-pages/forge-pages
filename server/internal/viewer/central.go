package viewer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/access/passwords"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

var (
	errTxNotFound = apierr.NotFound("transaction_not_found", "this sign-in link expired").
			WithHint("Go back to the site and try again.")
	errTxBrowser = apierr.Forbidden("transaction_browser_mismatch", "this sign-in was started in another browser").
			WithHint("Go back to the site and try again.")
	errModeChanged = apierr.Conflict("mode_changed", "the site's access settings changed").
			WithHint("Reload the page.")
	errLoginUnavailable = apierr.Unavailable("viewer_login_unavailable", "sign-in is not available for this site")
	errForgeUnavailable = apierr.Unavailable("forge_unavailable", "access couldn't be verified, try again later")
)

// Handler serves everything below /auth/viewer/ on the public_url host: the JSON endpoints under
// /auth/viewer/api/ and, for every other path, ui (the viewer SPA), with the full URL path.
func (v *Service) Handler(ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	api := apitypes.ViewerAPIPrefix
	mux.HandleFunc("GET "+apitypes.ViewerSessionPath, v.json(v.session))
	mux.HandleFunc("GET "+api+"/transactions/{tx}", v.json(v.transaction))
	mux.HandleFunc("POST "+api+"/transactions/{tx}/complete", v.json(v.complete))
	mux.HandleFunc("POST "+api+"/transactions/{tx}/password", v.json(v.password))
	mux.HandleFunc("POST "+api+"/transactions/{tx}/oauth", v.json(v.oauthStart))
	mux.HandleFunc("GET "+api+"/logout/{ticket}", v.json(v.logoutInfo))
	mux.HandleFunc("POST "+apitypes.ViewerLogoutPath, v.json(v.logout))
	mux.HandleFunc(api+"/", func(w http.ResponseWriter, r *http.Request) {
		v.writeError(w, r, apierr.NotFound("not_found", "no such endpoint"))
	})
	mux.Handle(apitypes.ViewerUIPath, ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w.Header())
		mux.ServeHTTP(w, r)
	})
}

// GET /auth/viewer/api/session
func (v *Service) session(w http.ResponseWriter, r *http.Request) (any, error) {
	token := v.ensureBrowser(w, r)
	out := apitypes.ViewerSession{CSRFToken: csrfToken(token), Identities: []apitypes.ViewerIdentity{}}
	b, ok, err := v.browserRow(r.Context(), token)
	if err != nil || !ok {
		return out, err
	}
	idents, err := v.Store.ListViewerIdentities(r.Context(), db.ListViewerIdentitiesParams{BrowserID: b.ID, Now: v.Now().Unix()})
	if err != nil {
		return nil, err
	}
	for _, i := range idents {
		out.Identities = append(out.Identities, v.identityView(i))
	}
	return out, nil
}

func (v *Service) identityView(i db.ViewerIdentity) apitypes.ViewerIdentity {
	typ := ""
	if f, ok := v.forgeConfig(i.Forge); ok {
		typ = f.Type
	}
	return apitypes.ViewerIdentity{Forge: i.Forge, ForgeType: typ, Username: i.Username}
}

// txContext is a transaction with what it signs in to.
type txContext struct {
	public  string // the public transaction ID
	tx      db.ViewerTransaction
	browser string // the central cookie
	project db.Project
	policy  access.Policy
	key     string
}

// loadTx loads the transaction of the request and binds it to the browser: the first browser that
// opens it owns it.
func (v *Service) loadTx(ctx context.Context, r *http.Request, browser string) (*txContext, error) {
	id := r.PathValue("tx")
	if !publicID.MatchString(id) {
		return nil, errTxNotFound
	}
	now := v.Now().Unix()
	tx, err := v.Store.GetViewerTransaction(ctx, db.GetViewerTransactionParams{ID: secretbox.Hash(id), Now: now})
	if store.IsNotFound(err) {
		return nil, errTxNotFound
	} else if err != nil {
		return nil, err
	}
	bh := secretbox.Hash(browser)
	if tx.BrowserHash == nil || *tx.BrowserHash != bh {
		n, err := v.Store.BindViewerTransaction(ctx, db.BindViewerTransactionParams{BrowserHash: &bh, ID: tx.ID, Now: now})
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errTxBrowser
		}
		tx.BrowserHash = &bh
	}
	p, err := v.Store.GetProject(ctx, tx.ProjectID)
	if err != nil {
		if store.IsNotFound(err) {
			return nil, errTxNotFound
		}
		return nil, err
	}
	policy, err := v.Access.Environment(ctx, v.Store.Queries, tx.ProjectID, int(tx.PreviewNumber))
	if err != nil {
		return nil, err
	}
	return &txContext{public: id, tx: tx, browser: browser, project: p, policy: policy, key: policy.Key(p.StableID)}, nil
}

// loginAvailable reports whether viewers can sign in with a project's forge.
func (v *Service) loginAvailable(p db.Project) bool {
	f, ok := v.forgeConfig(p.Forge)
	return ok && f.OAuth.ClientID != "" && v.Forges[p.Forge] != nil
}

// GET /auth/viewer/api/transactions/{tx}
func (v *Service) transaction(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	t, err := v.loadTx(ctx, r, v.ensureBrowser(w, r))
	if err != nil {
		return nil, err
	}
	out := apitypes.ViewerTransaction{Host: t.tx.Host, Mode: t.policy.Mode, ExpiresAt: time.Unix(t.tx.ExpiresAt, 0).UTC()}
	b, hasBrowser, err := v.browserRow(ctx, t.browser)
	if err != nil {
		return nil, err
	}
	loggedOut := false
	if hasBrowser {
		n, err := v.Store.ViewerPolicyLoggedOut(ctx, db.ViewerPolicyLoggedOutParams{BrowserID: b.ID, PolicyKey: t.key})
		if err != nil {
			return nil, err
		}
		loggedOut = n > 0
	}
	switch t.policy.Mode {
	case access.Public:
		out.AutoContinue = true
	case access.Password:
		if hasBrowser {
			_, err := v.Store.GetViewerPasswordGrant(ctx, db.GetViewerPasswordGrantParams{BrowserID: b.ID, PolicyKey: t.key, Now: v.Now().Unix()})
			if err != nil && !store.IsNotFound(err) {
				return nil, err
			}
			out.PasswordGranted = err == nil
			out.AutoContinue = out.PasswordGranted
		}
	case access.Private:
		fc, _ := v.forgeConfig(t.project.Forge)
		name := "the forge"
		if f, ok := v.Forges[t.project.Forge]; ok {
			name = f.DisplayName()
		}
		out.Forge = &apitypes.ViewerForge{Host: t.project.Forge, Type: fc.Type, Name: name}
		out.LoginAvailable = v.loginAvailable(t.project)
		if hasBrowser {
			ident, err := v.Store.GetViewerIdentity(ctx, db.GetViewerIdentityParams{BrowserID: b.ID, Forge: t.project.Forge, Now: v.Now().Unix()})
			if err != nil && !store.IsNotFound(err) {
				return nil, err
			}
			if err == nil {
				view := v.identityView(ident)
				out.SignedInAs = &view
				out.AutoContinue = !loggedOut
			}
		}
	}
	return out, nil
}

// requireTx is loadTx for state-changing requests: it checks the CSRF token first.
func (v *Service) requireTx(r *http.Request) (*txContext, error) {
	browser, err := v.requireBrowser(r)
	if err != nil {
		return nil, err
	}
	return v.loadTx(r.Context(), r, browser)
}

// POST /auth/viewer/api/transactions/{tx}/complete
func (v *Service) complete(w http.ResponseWriter, r *http.Request) (any, error) {
	t, err := v.requireTx(r)
	if err != nil {
		return nil, err
	}
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	ctx := r.Context()
	if !t.policy.Protected() {
		return apitypes.ViewerRedirect{RedirectURL: v.Cfg.SiteURL(t.tx.Host) + t.tx.ReturnPath}, nil
	}
	b, ok, err := v.browserRow(ctx, t.browser)
	if err != nil {
		return nil, err
	}
	now := v.Now().Unix()
	if t.policy.Mode == access.Password {
		if !ok {
			return nil, apierr.Unauthorized("password_required", "enter the site's password")
		}
		g, err := v.Store.GetViewerPasswordGrant(ctx, db.GetViewerPasswordGrantParams{BrowserID: b.ID, PolicyKey: t.key, Now: now})
		if store.IsNotFound(err) {
			return nil, apierr.Unauthorized("password_required", "enter the site's password")
		} else if err != nil {
			return nil, err
		}
		return v.issueCode(ctx, v.Store.Queries, t, b.ID, &g.ID, nil)
	}
	if !v.loginAvailable(t.project) {
		return nil, errLoginUnavailable
	}
	if !ok {
		return nil, loginRequired(t.project)
	}
	ident, err := v.Store.GetViewerIdentity(ctx, db.GetViewerIdentityParams{BrowserID: b.ID, Forge: t.project.Forge, Now: now})
	if store.IsNotFound(err) {
		return nil, loginRequired(t.project)
	} else if err != nil {
		return nil, err
	}
	vd := v.checkAccess(ctx, ident, t.project)
	switch vd {
	case denied:
		v.Log.Info("viewer access denied", "host", t.tx.Host, "forge", ident.Forge, "user", ident.Username)
		return nil, apierr.Forbidden("access_denied", "%s can't view this site", ident.Username).
			WithHint("Use another account.")
	case reauth:
		v.Log.Info("viewer forge sign-in expired", "forge", ident.Forge, "user", ident.Username)
		return nil, apierr.Unauthorized("forge_login_expired", "sign in with %s again", t.project.Forge)
	case unavailable:
		return nil, errForgeUnavailable
	}
	var out apitypes.ViewerRedirect
	err = v.Store.Tx(ctx, func(q *db.Queries) error {
		// Continuing explicitly as the signed-in account resumes automatic sign-in after a logout.
		if err := q.DeleteViewerPolicyLogout(ctx, db.DeleteViewerPolicyLogoutParams{BrowserID: b.ID, PolicyKey: t.key}); err != nil {
			return err
		}
		res, err := v.issueCode(ctx, q, t, b.ID, nil, &ident.ID)
		out = res
		return err
	})
	return out, err
}

func loginRequired(p db.Project) error {
	return apierr.Unauthorized("login_required", "sign in with %s to view this site", p.Forge)
}

// issueCode attaches a fresh single-use code for the transaction's destination and returns where to
// redeem it.
func (v *Service) issueCode(ctx context.Context, q *db.Queries, t *txContext, browserID int64, grantID, identityID *int64) (apitypes.ViewerRedirect, error) {
	code := secretbox.NewToken("fpvc_")
	n, err := q.IssueViewerCode(ctx, db.IssueViewerCodeParams{
		CodeHash: store.Ptr(secretbox.Hash(code)), CodeExpiresAt: store.Ptr(min(t.tx.ExpiresAt, v.Now().Add(codeTTL).Unix())),
		CodePolicyKey: &t.key, CodeBrowserID: &browserID, CodePasswordGrantID: grantID, CodeIdentityID: identityID,
		ID: t.tx.ID, BrowserHash: t.tx.BrowserHash, Now: v.Now().Unix(),
	})
	if err != nil {
		return apitypes.ViewerRedirect{}, err
	}
	if n == 0 {
		return apitypes.ViewerRedirect{}, errTxNotFound
	}
	return apitypes.ViewerRedirect{RedirectURL: v.Cfg.SiteURL(t.tx.Host) + apitypes.SiteAuthPath + "?code=" + code}, nil
}

// POST /auth/viewer/api/transactions/{tx}/password
func (v *Service) password(w http.ResponseWriter, r *http.Request) (any, error) {
	t, err := v.requireTx(r)
	if err != nil {
		return nil, err
	}
	var req apitypes.ViewerPasswordRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if t.policy.Mode != access.Password || t.policy.Row == nil || t.policy.Row.PasswordHash == nil {
		return nil, errModeChanged
	}
	ctx := r.Context()
	ip := throttle.ClientIP(r, v.Cfg.TrustedProxies())
	logArgs := []any{"host", t.tx.Host, "project", t.project.Name, "preview", t.tx.PreviewNumber, "ip", ip}
	finish, wait, allowed := v.Limiter.Begin(ip, t.key)
	if !allowed {
		v.Log.Warn("viewer password attempt throttled", logArgs...)
		return nil, tooMany(wait)
	}
	ok, err := passwords.Verify(ctx, *t.policy.Row.PasswordHash, req.Password)
	if errors.Is(err, passwords.ErrBusy) {
		finish(throttle.Aborted)
		v.Log.Warn("viewer password checks busy", logArgs...)
		return nil, &retryable{err: apierr.Unavailable("busy", "too many sign-ins are being checked, try again shortly"), after: time.Second}
	}
	if err != nil {
		finish(throttle.Aborted)
		return nil, err
	}
	if !ok {
		cooldown := finish(throttle.Failed)
		v.Log.Warn("viewer password rejected", logArgs...)
		if cooldown > 0 {
			v.Log.Warn("viewer password attempts locked", append(logArgs, "cooldown", cooldown.String())...)
		}
		return nil, apierr.Unauthorized("invalid_password", "wrong password")
	}
	finish(throttle.Succeeded)
	var out apitypes.ViewerRedirect
	err = v.Store.Tx(ctx, func(q *db.Queries) error {
		// The password was checked against the policy loaded before hashing; it must still be live.
		policy, err := v.Access.Environment(ctx, q, t.tx.ProjectID, int(t.tx.PreviewNumber))
		if err != nil {
			return err
		}
		if policy.Key(t.project.StableID) != t.key {
			return errModeChanged
		}
		b, err := v.storeBrowser(ctx, q, t.browser)
		if err != nil {
			return err
		}
		now := v.Now()
		g, err := q.UpsertViewerPasswordGrant(ctx, db.UpsertViewerPasswordGrantParams{
			BrowserID: b.ID, ProjectID: t.project.ID, PolicyKey: t.key, CreatedAt: now.Unix(),
			ExpiresAt: now.Add(v.Cfg.Access.Sessions.Password.D()).Unix(),
		})
		if err != nil {
			return err
		}
		if err := q.DeleteViewerPolicyLogout(ctx, db.DeleteViewerPolicyLogoutParams{BrowserID: b.ID, PolicyKey: t.key}); err != nil {
			return err
		}
		out, err = v.issueCode(ctx, q, t, b.ID, &g.ID, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	v.Log.Info("viewer password accepted", logArgs...)
	return out, nil
}

func tooMany(wait time.Duration) error {
	return &retryable{
		err:   apierr.TooManyRequests("too_many_attempts", "too many wrong passwords, try again later"),
		after: wait,
	}
}

// POST /auth/viewer/api/transactions/{tx}/oauth
func (v *Service) oauthStart(w http.ResponseWriter, r *http.Request) (any, error) {
	t, err := v.requireTx(r)
	if err != nil {
		return nil, err
	}
	var req apitypes.ViewerOAuthStartRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if t.policy.Mode != access.Private {
		return nil, errModeChanged
	}
	if !v.loginAvailable(t.project) {
		return nil, errLoginUnavailable
	}
	f := v.Forges[t.project.Forge]
	ctx := r.Context()
	if req.SwitchAccount {
		b, ok, err := v.browserRow(ctx, t.browser)
		if err != nil {
			return nil, err
		}
		if ok {
			if err := v.Store.DeleteViewerIdentity(ctx, db.DeleteViewerIdentityParams{BrowserID: b.ID, Forge: t.project.Forge}); err != nil {
				return nil, err
			}
		}
	}
	state := StatePrefix + secretbox.RandomID(16)
	verifier := oauth2.GenerateVerifier()
	n, err := v.Store.SetViewerTransactionOAuth(ctx, db.SetViewerTransactionOAuthParams{
		OauthState: store.Ptr(secretbox.Hash(state)), PkceVerifier: &verifier, OauthReturn: v.Box.Seal(t.public),
		ID: t.tx.ID, BrowserHash: t.tx.BrowserHash, Now: v.Now().Unix(),
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errTxNotFound
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if req.SwitchAccount {
		opts = append(opts, f.SwitchAccountOptions()...)
	}
	u := f.OAuthConfig(v.Cfg.OAuthCallbackURL(f.Host())).AuthCodeURL(state, opts...)
	return apitypes.ViewerOAuthStart{AuthorizeURL: u}, nil
}

// GET /auth/viewer/api/logout/{ticket}
func (v *Service) logoutInfo(w http.ResponseWriter, r *http.Request) (any, error) {
	t, err := v.logoutTicket(r, v.ensureBrowser(w, r), r.PathValue("ticket"))
	if err != nil {
		return nil, err
	}
	mode, err := v.Access.EffectiveMode(r.Context(), t.ProjectID, int(t.PreviewNumber))
	if err != nil {
		return nil, err
	}
	return apitypes.ViewerLogoutInfo{Host: t.Host, Mode: mode, ReturnURL: v.Cfg.SiteURL(t.Host) + "/"}, nil
}

var errTicketNotFound = apierr.NotFound("logout_ticket_not_found", "this sign-out link expired or was already used")

// logoutTicket loads a logout ticket of this browser.
func (v *Service) logoutTicket(r *http.Request, browser, id string) (db.GetViewerLogoutTicketRow, error) {
	ctx := r.Context()
	if !publicID.MatchString(id) {
		return db.GetViewerLogoutTicketRow{}, errTicketNotFound
	}
	t, err := v.Store.GetViewerLogoutTicket(ctx, db.GetViewerLogoutTicketParams{ID: secretbox.Hash(id), Now: v.Now().Unix()})
	if store.IsNotFound(err) {
		return t, errTicketNotFound
	} else if err != nil {
		return t, err
	}
	b, ok, err := v.browserRow(ctx, browser)
	if err != nil {
		return t, err
	}
	if !ok || b.ID != t.BrowserID {
		return t, errTicketNotFound
	}
	return t, nil
}

// POST /auth/viewer/api/logout
func (v *Service) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	browser, err := v.requireBrowser(r)
	if err != nil {
		return nil, err
	}
	var req apitypes.ViewerLogoutRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var ticket *db.GetViewerLogoutTicketRow
	if req.Ticket != "" {
		t, err := v.logoutTicket(r, browser, req.Ticket)
		if err == nil {
			ticket = &t
		} else if req.Scope != apitypes.ViewerLogoutAll {
			return nil, err
		}
	}
	out := apitypes.ViewerRedirect{}
	if ticket != nil {
		out.RedirectURL = v.Cfg.SiteURL(ticket.Host) + "/"
	}
	switch req.Scope {
	case apitypes.ViewerLogoutAll:
		b, ok, err := v.browserRow(ctx, browser)
		if err != nil {
			return nil, err
		}
		if ok {
			// Cascades to every grant, forge sign-in, local session and logout marker of the browser.
			if err := v.Store.DeleteViewerBrowser(ctx, b.ID); err != nil {
				return nil, err
			}
		}
		v.setCookie(w, browserCookie, "", 0)
		v.Log.Info("viewer signed out everywhere")
		return out, nil
	case apitypes.ViewerLogoutPolicy:
		if ticket == nil {
			return nil, errTicketNotFound
		}
		err := v.Store.Tx(ctx, func(q *db.Queries) error {
			if _, err := q.DeleteBrowserPolicySessions(ctx, db.DeleteBrowserPolicySessionsParams{BrowserID: ticket.BrowserID, PolicyKey: ticket.PolicyKey}); err != nil {
				return err
			}
			if err := q.DeleteViewerPasswordGrant(ctx, db.DeleteViewerPasswordGrantParams{BrowserID: ticket.BrowserID, PolicyKey: ticket.PolicyKey}); err != nil {
				return err
			}
			return q.AddViewerPolicyLogout(ctx, db.AddViewerPolicyLogoutParams{BrowserID: ticket.BrowserID, PolicyKey: ticket.PolicyKey, CreatedAt: v.Now().Unix()})
		})
		if err != nil {
			return nil, err
		}
		v.Log.Info("viewer signed out of a site", "host", ticket.Host)
		return out, nil
	}
	return nil, apierr.BadRequest("invalid_scope", "scope must be %q or %q", apitypes.ViewerLogoutPolicy, apitypes.ViewerLogoutAll)
}

// isViewerState reports whether an OAuth state belongs to a viewer sign-in.
func isViewerState(state string) bool { return strings.HasPrefix(state, StatePrefix) }
