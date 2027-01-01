package api

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/viewer"
	"github.com/forge-pages/forge-pages/server/internal/webui"
)

const loginBodyLimit = 2048

// POST /api/v1/auth/device: start a login (device flow, or browser fallback).
// With a session bearer token, the new identity is linked to that account.
func (a *API) loginStart(r *request) (any, error) {
	r.Body = http.MaxBytesReader(r.w, r.Body, loginBodyLimit)
	var body apitypes.LoginStartRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	if body.Forge == "" {
		hosts := loginForges(a)
		switch len(hosts) {
		case 0:
			return nil, apierr.BadRequest("login_disabled", "no forge on this server has login configured").
				WithHint("An operator adds an OAuth app under forges[].oauth in the server config.")
		case 1:
			body.Forge = hosts[0]
		default:
			return nil, apierr.BadRequest("forge_required", "choose a forge with --forge").WithHint("Forges with login: %s", strings.Join(hosts, ", "))
		}
	}
	var link *db.Account
	if r.principal != nil && r.principal.IsHuman() {
		link = r.principal.Account
	}
	return a.Accounts.StartLogin(r.ctx(), a.clientIP(r), body.Forge, body.Invite, link, body.Mode)
}

// clientIP is the address login limits count.
func (a *API) clientIP(r *request) string {
	return throttle.ClientIP(r.Request, a.Cfg.TrustedProxies())
}

// loginForges lists the forges that have an OAuth app configured.
func loginForges(a *API) []string {
	var hosts []string
	for _, f := range a.Cfg.Forges {
		if f.LoginEnabled() {
			hosts = append(hosts, f.Host)
		}
	}
	return hosts
}

// POST /api/v1/auth/poll {request_id, confirmation_code}
func (a *API) loginPoll(r *request) (any, error) {
	r.Body = http.MaxBytesReader(r.w, r.Body, loginBodyLimit)
	var body apitypes.LoginPollRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	res, err := a.Accounts.Poll(r.ctx(), body.RequestID, body.ConfirmationCode, r.UserAgent())
	if err != nil {
		return nil, err
	}
	if res.Status != accounts.PollDone {
		return apitypes.LoginPoll{Status: res.Status}, nil
	}
	if res.LinkedTo != nil {
		acc, err := a.Store.GetAccount(r.ctx(), *res.LinkedTo)
		if err != nil {
			return nil, err
		}
		account := accountViewOf(acc)
		return apitypes.LoginPoll{Status: res.Status, Linked: true, Account: &account}, nil
	}
	acc, _, err := a.Accounts.Authenticate(r.ctx(), res.SessionToken, r.UserAgent())
	if err != nil {
		return nil, err
	}
	account := accountViewOf(acc)
	return apitypes.LoginPoll{Status: res.Status, SessionToken: res.SessionToken, Account: &account}, nil
}

// POST /api/v1/auth/logout
func (a *API) logout(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	if err := a.Accounts.Logout(r.ctx(), *p.Session); err != nil {
		return nil, err // keep the cookie: the session is still valid
	}
	if r.browserToken != "" {
		a.setManagementCookie(r.w, "management", "", -1, http.SameSiteStrictMode)
	}
	return nil, nil
}

const resultCSS = `body{font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;margin:0;color:#222}main{max-width:32rem;text-align:center;padding:1rem}`

var resultPage = template.Must(template.New("r").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>forge-pages login</title>
<style>` + resultCSS + `</style>
</head><body><main>{{if .Confirmation}}<h1>Confirm sign-in</h1><p>Paste this code into the terminal where you started this login. Keep the code private.</p><p><code>{{.Confirmation}}</code></p>{{else}}<h1>Login failed</h1><p>{{.Msg}}</p>{{end}}</main></body></html>`))

func renderResult(w http.ResponseWriter, status int, confirmation, msg string) {
	w.Header().Set("Content-Security-Policy", webui.StaticPolicy(resultCSS))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	_ = resultPage.Execute(w, map[string]string{"Confirmation": confirmation, "Msg": msg})
}

func rejectBrowserHead(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodGet)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// renderError shows a failed browser login. Only API errors are shown; others are logged.
func (a *API) renderError(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := http.StatusInternalServerError, "internal error"
	if e, ok := apierr.As(err); ok {
		status, msg = e.Status, e.Error()
	} else {
		a.Log.Error("browser login", "path", r.URL.Path, "err", err)
	}
	renderResult(w, status, "", msg)
}

// GET /auth/{forge}/start?req=<id>
func (a *API) browserStart(w http.ResponseWriter, r *http.Request) {
	u, err := a.Accounts.BrowserStart(r.Context(), r.PathValue("forge"), r.URL.Query().Get("req"))
	if err != nil {
		a.renderError(w, r, err)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u, http.StatusFound) //nolint:gosec // G710: u is the configured forge's OAuth authorize URL
}

// GET /auth/{forge}/callback?code=…&state=…
func (a *API) browserCallback(w http.ResponseWriter, r *http.Request) {
	if a.Viewer != nil && viewer.IsCallback(r) {
		a.Viewer.HandleCallback(w, r)
		return
	}
	q := r.URL.Query()
	if strings.HasPrefix(q.Get("state"), accounts.ManagementStatePrefix) {
		a.finishManagementLogin(w, r)
		return
	}
	confirmation, err := a.Accounts.BrowserCallback(r.Context(), r.PathValue("forge"), q.Get("state"), q.Get("code"), q.Get("error"))
	if err != nil {
		a.renderError(w, r, err)
		return
	}
	renderResult(w, http.StatusOK, confirmation, "")
}
