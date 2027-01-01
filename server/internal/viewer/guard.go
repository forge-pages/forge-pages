package viewer

import (
	"context"
	"crypto/subtle"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/httpjson"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tokenscope"
	"github.com/forge-pages/forge-pages/server/internal/webui"
)

// maxReturnPath bounds the local path and query a sign-in returns to.
const maxReturnPath = 2048

// Environment is a resolved site environment.
type Environment struct {
	Host      string // the normalized request host
	ProjectID int64
	Preview   int // 0: production
}

// Guard runs before a site serves anything (spec 11.6). It handles the reserved routes and decides
// whether the request may see the environment: serve reports whether the caller goes on to serve
// the site, protected whether the environment is protected, in which case every response must carry
// the protected headers (SetProtectedHeaders), whatever the repo config says.
func (v *Service) Guard(w http.ResponseWriter, r *http.Request, env Environment) (serve, protected bool) {
	ctx := r.Context()
	reserved := r.URL.Path == apitypes.SiteAuthPath || r.URL.Path == apitypes.SiteLogoutPath
	policy, err := v.Access.Environment(ctx, v.Store.Queries, env.ProjectID, env.Preview)
	if err != nil {
		v.Log.Error("resolving access policy", "host", env.Host, "err", err)
		// The environment may be protected: its headers apply to this error too.
		SetProtectedHeaders(w.Header())
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false, true
	}
	if !policy.Protected() && !reserved {
		return true, false
	}
	setNoStore(w.Header())
	p, err := v.Store.GetProject(ctx, env.ProjectID)
	if err != nil {
		v.Log.Error("loading project", "host", env.Host, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false, true
	}
	switch r.URL.Path {
	case apitypes.SiteAuthPath:
		v.redeem(w, r, env, p)
		return false, true
	case apitypes.SiteLogoutPath:
		v.siteLogout(w, r, env)
		return false, true
	}

	if auth, present := r.Header["Authorization"]; present {
		return v.bearerOK(w, r, auth, env, p), true
	}
	switch vd := v.localSession(r, env, p, policy); vd {
	case allowed:
		return true, true
	case denied:
		v.deny(w, r, http.StatusForbidden, "You can't view this site",
			"The account you signed in with has no access to this site.")
		return false, true
	case unavailable:
		v.retryLater(w, r, "Access to this site couldn't be verified right now.")
		return false, true
	}
	if navigation(r) {
		v.startLogin(w, r, env)
		return false, true
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="forge-pages"`)
	http.Error(w, "authentication required", http.StatusUnauthorized)
	return false, true
}

// bearerOK authenticates a project token (spec 11.5). A request that carries an Authorization header
// is judged by it alone: an invalid bearer is 401 even with a valid session cookie.
func (v *Service) bearerOK(w http.ResponseWriter, r *http.Request, auth []string, env Environment, p db.Project) bool {
	unauthorized := func(msg string) bool {
		w.Header().Set("WWW-Authenticate", `Bearer realm="forge-pages", error="invalid_token"`)
		http.Error(w, msg, http.StatusUnauthorized)
		return false
	}
	scheme, secret, _ := strings.Cut(strings.TrimSpace(strings.Join(auth, "")), " ")
	secret = strings.TrimSpace(secret)
	if len(auth) != 1 || !strings.EqualFold(scheme, "Bearer") || secret == "" {
		return unauthorized("invalid authorization")
	}
	t, err := v.Tokens.ProjectToken(r.Context(), secret)
	if err != nil {
		e, ok := apierr.As(err)
		switch {
		case ok && e.Status == http.StatusUnauthorized:
			return unauthorized("invalid token")
		case ok && e.Status == http.StatusForbidden:
			http.Error(w, "forbidden", http.StatusForbidden)
		case ok && e.Status == http.StatusServiceUnavailable:
			w.Header().Set("Retry-After", retryAfter)
			http.Error(w, "access couldn't be verified, try again later", http.StatusServiceUnavailable)
		default:
			v.Log.Error("verifying a project token", "host", env.Host, "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return false
	}
	scope := apitypes.ScopeProductionRead
	if env.Preview > 0 {
		scope = apitypes.ScopePreviewRead
	}
	if t.Forge != p.Forge || t.ForgeRepoID != p.ForgeRepoID || tokenscope.Require(t, scope, env.Preview) != nil {
		v.Log.Info("project token lacks read access", "host", env.Host, "token", t.ID, "scope", scope)
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// localSession checks the site host's session cookie against the environment's current policy.
// Anything but a valid, current session is reauth: sign in.
func (v *Service) localSession(r *http.Request, env Environment, p db.Project, policy access.Policy) verdict {
	token, ok := v.cookie(r, sessionCookie)
	if !ok {
		return reauth
	}
	ctx := r.Context()
	s, err := v.Store.GetViewerSessionByHash(ctx, db.GetViewerSessionByHashParams{TokenHash: secretbox.Hash(token), Now: v.Now().Unix()})
	if err != nil {
		if !store.IsNotFound(err) {
			v.Log.Error("loading a viewer session", "err", err)
			return unavailable
		}
		return reauth
	}
	if s.Host != env.Host || s.ProjectID != env.ProjectID || s.PreviewNumber != int64(env.Preview) ||
		s.PolicyKey != policy.Key(p.StableID) {
		return reauth
	}
	switch policy.Mode {
	case access.Password:
		if s.PasswordGrantID == nil {
			return reauth
		}
		return allowed
	case access.Private:
		if s.IdentityID == nil {
			return reauth
		}
		ident, err := v.Store.GetViewerIdentityByID(ctx, *s.IdentityID)
		if err != nil || ident.ExpiresAt <= v.Now().Unix() {
			return reauth
		}
		vd := v.checkAccess(ctx, ident, p)
		if vd != allowed {
			v.Log.Info("viewer access check", "host", env.Host, "forge", ident.Forge, "user", ident.Username, "result", vd.String())
		}
		return vd
	}
	return reauth
}

// navigation reports whether a request is a browser's top-level document navigation.
func navigation(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		dest := r.Header.Get("Sec-Fetch-Dest")
		return mode == "navigate" && (dest == "document" || dest == "")
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// returnPath is the local path and query of a request, safe to redirect to on the same host.
func returnPath(r *http.Request) string {
	p := r.URL.RequestURI()
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\r\n") {
		return "/"
	}
	p = "/" + strings.TrimLeft(p, "/")
	if len(p) > maxReturnPath {
		return "/"
	}
	return p
}

// startLogin stores a sign-in transaction for the destination, binds it to this browser on the site
// host and sends the browser to the central sign-in page.
func (v *Service) startLogin(w http.ResponseWriter, r *http.Request, env Environment) {
	if wait, ok := v.LoginStarts.Hit(throttle.ClientIP(r, v.Cfg.TrustedProxies()), "start"); !ok {
		v.Log.Warn("too many viewer sign-ins started from one address", "host", env.Host)
		v.retry(w, r, http.StatusTooManyRequests, wait, "Too many sign-ins were started from your network.")
		return
	}
	binding, known := v.cookie(r, loginCookie)
	if !known {
		binding = secretbox.NewToken("fpvl_")
	}
	id, hash := newID()
	now := v.Now()
	var n int64
	err := v.Store.Tx(r.Context(), func(q *db.Queries) error {
		if known {
			if _, err := q.TrimViewerTransactions(r.Context(), db.TrimViewerTransactionsParams{
				BindingHash: secretbox.Hash(binding), Host: env.Host, Keep: maxPendingLoginsPerBrowser - 1,
			}); err != nil {
				return err
			}
		}
		var err error
		n, err = q.CreateViewerTransaction(r.Context(), db.CreateViewerTransactionParams{
			ID: hash, BindingHash: secretbox.Hash(binding), Host: env.Host, ProjectID: env.ProjectID,
			PreviewNumber: int64(env.Preview), ReturnPath: returnPath(r), CreatedAt: now.Unix(),
			ExpiresAt: now.Add(transactionTTL).Unix(), MaxPending: maxPendingLogins,
		})
		return err
	})
	if err != nil {
		v.Log.Error("storing a viewer sign-in", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if n == 0 {
		v.Log.Warn("too many pending viewer sign-ins")
		v.retryLater(w, r, "Too many sign-ins are in progress right now.")
		return
	}
	v.setCookie(w, loginCookie, binding, transactionTTL)
	http.Redirect(w, r, v.Cfg.PublicURL+apitypes.ViewerUIPath+"?tx="+id, http.StatusFound)
}

// redeem turns a single-use code from the central sign-in into a local session (spec 11.4 step 4).
func (v *Service) redeem(w http.ResponseWriter, r *http.Request, env Environment, p db.Project) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	fail := func(reason string) {
		v.Log.Info("viewer code rejected", "host", env.Host, "reason", reason)
		v.page(w, r, http.StatusBadRequest, "Sign-in link expired",
			"This sign-in link is invalid, expired or was already used.", "/", "Try again")
	}
	code := r.URL.Query().Get("code")
	if !tokenValue.MatchString(code) {
		fail("malformed")
		return
	}
	binding, _ := v.cookie(r, loginCookie)
	var tx db.ViewerTransaction
	var token, rejected string
	var lifetime time.Duration
	// Serialize consumption and session creation with preview deletion. Rejections still
	// commit the consumption so a failed redemption cannot be retried.
	err := v.Store.Tx(ctx, func(q *db.Queries) error {
		now := v.Now()
		var err error
		tx, err = q.ConsumeViewerCode(ctx, db.ConsumeViewerCodeParams{CodeHash: store.Ptr(secretbox.Hash(code)), Now: store.Ptr(now.Unix())})
		if err != nil {
			return err
		}
		switch {
		case tx.Host != env.Host || tx.ProjectID != env.ProjectID || tx.PreviewNumber != int64(env.Preview):
			rejected = "host"
			return nil
		case binding == "" || subtle.ConstantTimeCompare([]byte(secretbox.Hash(binding)), []byte(tx.BindingHash)) != 1:
			rejected = "browser"
			return nil
		}
		policy, err := v.Access.Environment(ctx, q, env.ProjectID, env.Preview)
		if err != nil || !policy.Protected() {
			return err
		}
		key := policy.Key(p.StableID)
		if tx.CodePolicyKey == nil || *tx.CodePolicyKey != key || tx.CodeBrowserID == nil {
			rejected = "policy"
			return nil
		}
		expires, ok := v.grantExpiry(ctx, q, tx, policy.Mode)
		if !ok {
			rejected = "grant"
			return nil
		}
		token = secretbox.NewToken("fpvs_")
		lifetime = expires.Sub(now)
		_, err = q.CreateViewerSession(ctx, db.CreateViewerSessionParams{
			TokenHash: secretbox.Hash(token), Host: env.Host, ProjectID: env.ProjectID, PreviewNumber: int64(env.Preview),
			PolicyKey: key, BrowserID: *tx.CodeBrowserID, PasswordGrantID: tx.CodePasswordGrantID, IdentityID: tx.CodeIdentityID,
			CreatedAt: now.Unix(), ExpiresAt: expires.Unix(),
		})
		return err
	})
	if store.IsNotFound(err) {
		fail("unknown")
		return
	}
	if err != nil {
		v.Log.Error("redeeming a viewer code", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if rejected != "" {
		fail(rejected)
		return
	}
	v.setCookie(w, loginCookie, "", 0)
	if token != "" {
		v.setCookie(w, sessionCookie, token, lifetime)
	}
	http.Redirect(w, r, tx.ReturnPath, http.StatusSeeOther)
}

// grantExpiry returns when the central grant behind a code ends; a local session can't outlive it.
func (v *Service) grantExpiry(ctx context.Context, q *db.Queries, tx db.ViewerTransaction, mode string) (time.Time, bool) {
	now := v.Now().Unix()
	var exp int64
	switch {
	case mode == access.Password && tx.CodePasswordGrantID != nil && tx.CodeIdentityID == nil:
		g, err := q.GetViewerPasswordGrantByID(ctx, *tx.CodePasswordGrantID)
		if err != nil || g.BrowserID != *tx.CodeBrowserID {
			return time.Time{}, false
		}
		exp = g.ExpiresAt
	case mode == access.Private && tx.CodeIdentityID != nil && tx.CodePasswordGrantID == nil:
		i, err := q.GetViewerIdentityByID(ctx, *tx.CodeIdentityID)
		if err != nil || i.BrowserID != *tx.CodeBrowserID {
			return time.Time{}, false
		}
		exp = i.ExpiresAt
	default:
		return time.Time{}, false
	}
	if exp <= now {
		return time.Time{}, false
	}
	return time.Unix(exp, 0), true
}

// siteLogout hands the local session to the central logout page through a short-lived ticket.
func (v *Service) siteLogout(w http.ResponseWriter, r *http.Request, env Environment) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	target := v.Cfg.PublicURL + apitypes.ViewerLogoutUIPath
	ctx := r.Context()
	if token, ok := v.cookie(r, sessionCookie); ok {
		s, err := v.Store.GetViewerSessionByHash(ctx, db.GetViewerSessionByHashParams{TokenHash: secretbox.Hash(token), Now: v.Now().Unix()})
		if err == nil && s.Host == env.Host {
			id, hash := newID()
			now := v.Now()
			if err := v.Store.CreateViewerLogoutTicket(ctx, db.CreateViewerLogoutTicketParams{
				ID: hash, SessionID: s.ID, CreatedAt: now.Unix(), ExpiresAt: now.Add(logoutTicketTTL).Unix(),
			}); err != nil {
				v.Log.Error("storing a logout ticket", "err", err)
			} else {
				target += "?ticket=" + id
			}
		}
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// deny answers a signed-in viewer who may not see the environment: a page offering another account
// for navigations, text otherwise. It never names the repository or its owner.
func (v *Service) deny(w http.ResponseWriter, r *http.Request, status int, title, msg string) {
	if !navigation(r) {
		http.Error(w, strings.ToLower(title), status)
		return
	}
	v.page(w, r, status, title, msg, apitypes.SiteLogoutPath, "Use another account")
}

// retryLater answers 503 when access can't be decided right now. The viewer's sign-in is fine, so
// the page offers to retry the same page, not to switch accounts.
func (v *Service) retryLater(w http.ResponseWriter, r *http.Request, msg string) {
	v.retry(w, r, http.StatusServiceUnavailable, 0, msg)
}

// retry answers status with a page that offers to retry the same page. wait 0 suggests retryAfter.
func (v *Service) retry(w http.ResponseWriter, r *http.Request, status int, wait time.Duration, msg string) {
	if wait > 0 {
		w.Header().Set("Retry-After", httpjson.Seconds(wait))
	} else {
		w.Header().Set("Retry-After", retryAfter)
	}
	if !navigation(r) {
		http.Error(w, "try again later", status)
		return
	}
	v.page(w, r, status, "Try again in a moment", msg+" Please try again shortly.", returnPath(r), "Try again")
}

const pageCSS = `:root{color-scheme:light dark}body{font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;margin:0;background:Canvas;color:CanvasText}main{text-align:center;max-width:32rem;padding:1rem}h1{font-size:1.5rem}a.button{display:inline-block;padding:.5rem 1rem;border-radius:.5rem;border:1px solid currentColor;text-decoration:none;color:inherit}footer{margin-top:2rem;font-size:.8rem;opacity:.6}`

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>` + pageCSS + `</style>
</head><body><main><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Link}}<p><a class="button" href="{{.Link}}">{{.LinkText}}</a></p>{{end}}<footer>forge-pages</footer></main></body></html>
`))

func (v *Service) page(w http.ResponseWriter, r *http.Request, status int, title, msg, link, linkText string) {
	w.Header().Set("Content-Security-Policy", webui.StaticPolicy(pageCSS))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_ = pageTemplate.Execute(w, map[string]string{"Title": title, "Message": msg, "Link": link, "LinkText": linkText})
}
