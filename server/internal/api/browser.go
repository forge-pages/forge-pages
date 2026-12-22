package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/managementui"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func (a *API) cookieName(kind string) string {
	if a.Cfg.LocalHTTP() {
		return "fp-dev-" + kind
	}
	return "__Host-fp-" + kind
}

func (a *API) setManagementCookie(w http.ResponseWriter, kind, value string, age int, mode http.SameSite) {
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(kind), Value: value, Path: "/", Secure: !a.Cfg.LocalHTTP(), HttpOnly: true, SameSite: mode, MaxAge: age}) //nolint:gosec // G124: only localhost uses HTTP. All paths set Strict or Lax.
}

func csrf(token string) string { return secretbox.Hash("management-csrf:" + token) }

func (a *API) authenticate(r *request) (*auth.Principal, error) {
	if len(r.Header.Values("Authorization")) > 1 {
		return nil, apierr.Unauthorized("invalid_token", "ambiguous authorization header")
	}
	if len(r.Header.Values("Authorization")) != 0 {
		if auth.Bearer(r.Request) == "" {
			return nil, apierr.Unauthorized("invalid_token", "invalid authorization header")
		}
		return a.Auth.Authenticate(r.ctx(), r.Request)
	}
	switch r.URL.Path {
	case apitypes.LoginPollPath, apitypes.LoginStartPath, apitypes.DeploymentsPath, apitypes.ServerPath, apitypes.ForgesPath:
		return nil, nil
	}
	if !a.Cfg.Web.Enabled {
		return nil, nil
	}
	cookie, err := r.Cookie(a.cookieName("management"))
	if errors.Is(err, http.ErrNoCookie) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	acc, sess, err := a.Accounts.Authenticate(r.ctx(), cookie.Value, r.UserAgent())
	if err != nil || sess.Client != accounts.ClientBrowser {
		if r.URL.Path == "/api/v1/auth/browser" {
			return nil, nil
		}
		return nil, apierr.Unauthorized("session_invalid", "browser session expired")
	}
	// Sites share the server's registrable domain, so SameSite=Strict still sends the cookie with
	// their requests. Browsers say where a request came from: only the dashboard itself, or the
	// person typing a URL, may use the session.
	if site := r.Header.Values("Sec-Fetch-Site"); len(site) > 1 || (len(site) == 1 && site[0] != "same-origin" && site[0] != "none") {
		return nil, apierr.Forbidden("cross_site", "the browser session only works from the dashboard itself")
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != a.Cfg.PublicURL || len(r.Header.Values("X-Forge-Pages-CSRF")) != 1 || subtle.ConstantTimeCompare([]byte(csrf(cookie.Value)), []byte(r.Header.Get("X-Forge-Pages-CSRF"))) != 1) {
		return nil, apierr.Forbidden("invalid_csrf", "invalid origin or CSRF token")
	}
	r.browserToken = cookie.Value
	return &auth.Principal{Account: &acc, Session: &sess}, nil
}

func (a *API) browserSession(r *request) (any, error) {
	if r.browserToken == "" {
		return nil, apierr.Unauthorized("unauthenticated", "browser login required")
	}
	return wire.BrowserSession{Account: accountViewOf(*r.principal.Account), CsrfToken: csrf(r.browserToken)}, nil
}

// localRoute reports whether dest is a dashboard page to return to after a login, never another site.
func localRoute(dest string) bool {
	u, err := url.ParseRequestURI(dest)
	return err == nil && !u.IsAbs() && u.Host == "" && !strings.ContainsAny(dest, "#\\") && !strings.ContainsAny(u.Path, "\\%") && managementui.Route(u.Path)
}

func (a *API) startBrowserLogin(r *request) (any, error) {
	if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != a.Cfg.PublicURL || r.Header.Get("Authorization") != "" {
		return nil, apierr.Forbidden("invalid_origin", "same-origin browser required")
	}
	r.Body = http.MaxBytesReader(r.w, r.Body, loginBodyLimit)
	var body wire.BrowserStartRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	var link *db.Session
	switch body.Intent {
	case "login":
	case "link":
		if r.browserToken == "" || body.Invite != nil {
			return nil, apierr.Forbidden("session_required", "linking requires a browser session")
		}
		link = r.principal.Session
	default:
		return nil, apierr.BadRequest("invalid_intent", "expected login or link")
	}
	dest := "/projects"
	if body.ReturnTo != nil {
		if dest = *body.ReturnTo; !localRoute(dest) {
			return nil, apierr.BadRequest("invalid_return", "invalid return route")
		}
	}
	invite := ""
	if body.Invite != nil {
		invite = *body.Invite
	}
	binding := secretbox.RandomID(32)
	target, err := a.Accounts.BeginManagement(r.ctx(), body.Forge, invite, dest, binding, link)
	if err != nil {
		return nil, err
	}
	a.setManagementCookie(r.w, "flow", binding, 900, http.SameSiteLaxMode)
	return wire.BrowserStart{AuthorizationUrl: target}, nil
}

func (a *API) finishManagementLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !a.Cfg.Web.Enabled {
		http.NotFound(w, r)
		return
	}
	cookie, err := r.Cookie(a.cookieName("flow"))
	if err != nil {
		http.Redirect(w, r, "/login?error=login_expired", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	code := q.Get("code")
	if q.Get("error") != "" {
		code = ""
	}
	token, dest, err := a.Accounts.FinishManagement(r.Context(), r.PathValue("forge"), q.Get("state"), cookie.Value, code, r.UserAgent())
	if err != nil {
		reason := "login_failed"
		if e, ok := apierr.As(err); ok {
			reason = e.Code
		}
		back := url.Values{"error": {reason}}
		if dest != "" && dest != "/projects" { // trying again still leads there
			back.Set("return_to", dest)
		}
		http.Redirect(w, r, "/login?"+back.Encode(), http.StatusSeeOther)
		return
	}
	a.setManagementCookie(w, "flow", "", -1, http.SameSiteLaxMode)
	if token != "" {
		a.setManagementCookie(w, "management", token, int(a.Cfg.Sessions.TTL.D().Seconds()), http.SameSiteStrictMode)
	}
	http.Redirect(w, r, dest, http.StatusSeeOther) //nolint:gosec // G710: server-stored local route validated on start.
}
func sessionID(s db.Session) string { return secretbox.Hash("session-id:" + s.TokenHash)[:24] }
func (a *API) sessions(r *request) ([]db.Session, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	return a.Store.ListSessions(r.ctx(), db.ListSessionsParams{AccountID: p.Account.ID, Now: a.Now().Unix()})
}

func (a *API) listSessions(r *request) (any, error) {
	rows, err := a.sessions(r)
	if err != nil {
		return nil, err
	}
	out := []wire.Session{}
	for _, s := range rows {
		out = append(out, wire.Session{Id: sessionID(s), Current: s.ID == r.principal.Session.ID, Client: accounts.ClientName(s), CreatedAt: store.Time(s.CreatedAt), LastUsedAt: store.Time(s.LastUsedAt), ExpiresAt: store.Time(s.ExpiresAt)})
	}
	return page(r, out, "created_at last_used_at expires_at", "desc")
}

func (a *API) revokeSession(r *request) (any, error) {
	rows, err := a.sessions(r)
	if err != nil {
		return nil, err
	}
	for _, s := range rows {
		if sessionID(s) == r.PathValue("id") {
			return nil, a.Accounts.Logout(r.ctx(), s)
		}
	}
	return nil, apierr.NotFound("session_not_found", "session not found")
}

func (a *API) revokeOthers(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("except_current") != "true" {
		return nil, apierr.BadRequest("invalid_request", "except_current=true required")
	}
	return nil, a.Accounts.RevokeSessions(r.ctx(), p.Account.ID, p.Session.ID)
}

func (a *API) revokeAll(r *request) (any, error) {
	p, err := r.admin()
	if err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	if id == p.Account.ID {
		return nil, apierr.BadRequest("invalid_request", "use your own session controls")
	}
	return nil, a.Accounts.RevokeSessions(r.ctx(), id, 0)
}
