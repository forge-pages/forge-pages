// Package api implements the HTTP API (/api/v1), the browser login endpoints (/auth/…) and /healthz.
package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/version"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/deploy"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/httpjson"
	"github.com/forge-pages/forge-pages/server/internal/managementui"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/repoaccess"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
	"github.com/forge-pages/forge-pages/server/internal/viewer"
	"github.com/forge-pages/forge-pages/server/internal/viewerui"
)

// API holds the services behind the HTTP handlers.
type API struct {
	Cfg        *config.Server
	Store      *store.Store
	Auth       *auth.Authenticator
	Accounts   *accounts.Service
	Perms      *perms.Service
	Observer   *projects.Observer
	Namespaces *namespaces.Service
	Deploy     *deploy.Service
	Domains    *domains.Service
	Tokens     *deploytokens.Service
	Repos      *repoaccess.Service
	TLS        TLS // nil when the server manages no certificates (local HTTP)
	Access     *access.Service
	Viewer     *viewer.Service
	Forges     forge.Registry
	Log        *slog.Logger
	Now        func() time.Time

	discoveryOnce   sync.Once
	discoveryCache  *ttlcache.Cache[discoveryKey, discovered]
	discoveryFlight singleflight.Group
	canEnableCache  *ttlcache.Cache[canEnableKey, bool]
	privacyOnce     sync.Once
	privacyCache    *ttlcache.Cache[string, bool]
	privacyFlight   singleflight.Group
}

// privacyTTL bounds how long a repository's visibility is reused for warnings.
const privacyTTL = 5 * time.Minute

func (a *API) privacy() *ttlcache.Cache[string, bool] {
	a.privacyOnce.Do(func() { a.privacyCache = ttlcache.New[string, bool](privacyTTL, a.Now) })
	return a.privacyCache
}

// Handler returns the router for the API host.
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", a.healthz)
	if a.Cfg.Web.Enabled {
		m.Handle("/", a.onPublicHost(managementui.Handler()))
		m.HandleFunc("POST /api/v1/auth/browser", a.wrap(a.startBrowserLogin))
		m.HandleFunc("GET /api/v1/auth/session", a.wrap(a.browserSession))
	} else {
		m.HandleFunc("GET /{$}", a.landing)
	}
	m.HandleFunc("GET /api/v1/me/sessions", a.wrap(a.listSessions))
	m.HandleFunc("DELETE /api/v1/me/sessions/{id}", a.wrap(a.revokeSession))
	m.HandleFunc("DELETE /api/v1/me/sessions", a.wrap(a.revokeOthers))
	m.HandleFunc("DELETE /api/v1/users/{id}/sessions", a.wrap(a.revokeAll))

	// Login.
	m.HandleFunc("POST /api/v1/auth/device", a.wrap(a.loginStart))
	m.HandleFunc("POST /api/v1/auth/poll", a.wrap(a.loginPoll))
	m.HandleFunc("POST /api/v1/auth/logout", a.wrap(a.logout))
	m.HandleFunc("GET /auth/{forge}/start", a.browserStart)
	m.HandleFunc("GET /auth/{forge}/callback", a.browserCallback)
	m.HandleFunc("HEAD /auth/{forge}/start", rejectBrowserHead)
	m.HandleFunc("HEAD /auth/{forge}/callback", rejectBrowserHead)
	m.HandleFunc("GET /api/v1/forges", a.wrap(a.listForges))
	m.HandleFunc("GET /api/v1/server", a.wrap(a.serverInfo))

	// CI.
	m.HandleFunc("POST /api/v1/deployments", a.wrap(a.createDeployment))
	m.HandleFunc("DELETE /api/v1/projects/{p}/previews/{n}", a.wrap(a.deletePreview))

	m.HandleFunc("GET /api/v1/projects/{p}/deployments/{id}", a.wrap(a.getDeployment))
	m.HandleFunc("GET /api/v1/projects/{p}/deployments/{id}/files", a.wrap(a.listDeploymentFiles))
	m.HandleFunc("GET /api/v1/projects/{p}/deployments/{id}/files/content", a.wrap(a.getDeploymentFile))
	m.HandleFunc("GET /api/v1/memberships", a.wrap(a.listMembers))
	m.HandleFunc("GET /api/v1/namespace-impact", a.wrap(a.namespaceImpact))
	m.HandleFunc("GET /api/v1/users/{id}/impact", a.wrap(a.userImpact))
	m.HandleFunc("GET /api/v1/repositories", a.wrap(a.listRepositories))
	// Humans.
	m.HandleFunc("GET /api/v1/me", a.wrap(a.me))
	m.HandleFunc("DELETE /api/v1/me/identities/{id}", a.wrap(a.unlinkIdentity))
	m.HandleFunc("GET /api/v1/projects", a.wrap(a.listProjects))
	m.HandleFunc("GET /api/v1/projects/{p}", a.wrap(a.getProject))
	m.HandleFunc("POST /api/v1/projects", a.wrap(a.createProject))
	m.HandleFunc("PATCH /api/v1/projects/{p}", a.wrap(a.patchProject))
	m.HandleFunc("GET /api/v1/projects/{p}/access", a.wrap(a.getAccess))
	m.HandleFunc("PUT /api/v1/projects/{p}/access/production", a.wrap(a.putProductionAccess))
	m.HandleFunc("PUT /api/v1/projects/{p}/access/previews", a.wrap(a.putPreviewsAccess))
	m.HandleFunc("GET /api/v1/projects/{p}/previews/{n}/access", a.wrap(a.getPreviewAccess))
	m.HandleFunc("PUT /api/v1/projects/{p}/previews/{n}/access", a.wrap(a.putPreviewAccess))
	m.HandleFunc("DELETE /api/v1/projects/{p}", a.wrap(a.deleteProject))
	m.HandleFunc("GET /api/v1/projects/{p}/deployments", a.wrap(a.listDeployments))
	m.HandleFunc("POST /api/v1/projects/{p}/rollback", a.wrap(a.rollback))
	m.HandleFunc("GET /api/v1/projects/{p}/previews", a.wrap(a.listPreviews))
	m.HandleFunc("GET /api/v1/projects/{p}/tokens", a.wrap(a.listTokens))
	m.HandleFunc("POST /api/v1/projects/{p}/tokens", a.wrap(a.createToken))
	m.HandleFunc("DELETE /api/v1/tokens/{id}", a.wrap(a.revokeToken))
	m.HandleFunc("GET /api/v1/projects/{p}/domain", a.wrap(a.domainStatus))
	m.HandleFunc("POST /api/v1/projects/{p}/domain/recheck", a.wrap(a.domainRecheck))
	m.HandleFunc("GET /api/v1/namespaces", a.wrap(a.listNamespaces))
	m.HandleFunc("POST /api/v1/namespaces", a.wrap(a.enableNamespace))
	m.HandleFunc("GET /api/v1/namespaces/{ns...}", a.wrap(a.getNamespace))
	m.HandleFunc("DELETE /api/v1/namespaces/{ns...}", a.wrap(a.disableNamespace))
	m.HandleFunc("DELETE /api/v1/memberships/{ns...}", a.wrap(a.endMembership))
	m.HandleFunc("GET /api/v1/tls", a.wrap(a.tlsInventory))
	m.HandleFunc("POST /api/v1/tls/retry", a.wrap(a.tlsRetry))
	m.HandleFunc("GET /api/v1/invites", a.wrap(a.listInvites))
	m.HandleFunc("POST /api/v1/invites", a.wrap(a.createInvite))
	m.HandleFunc("DELETE /api/v1/invites/{id}", a.wrap(a.revokeInvite))
	m.HandleFunc("GET /api/v1/users", a.wrap(a.listUsers))
	m.HandleFunc("PATCH /api/v1/users/{id}", a.wrap(a.patchUser))
	m.HandleFunc("DELETE /api/v1/users/{id}", a.wrap(a.removeUser))

	m.HandleFunc("/api/", a.wrap(func(*request) (any, error) {
		return nil, apierr.NotFound("not_found", "no such API endpoint")
	}))
	if a.Viewer == nil {
		return a.guardCookies(m)
	}

	top := http.NewServeMux()
	top.Handle(viewerui.Prefix, a.Viewer.Handler(viewerui.Handler()))
	top.Handle("/", a.guardCookies(m))
	return top
}

func (a *API) guardCookies(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if a.Cfg.Web.Enabled && (r.URL.Path == browserLoginPath || r.URL.Path == "/api/v1/auth/logout" || (strings.HasPrefix(r.URL.Path, "/auth/") && strings.HasSuffix(r.URL.Path, "/callback"))) {
			h.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(cookieGuard{w}, r)
	})
}

type cookieGuard struct{ http.ResponseWriter }

func (c cookieGuard) WriteHeader(code int) {
	c.Header().Del("Set-Cookie")
	c.ResponseWriter.WriteHeader(code)
}

func (c cookieGuard) Write(b []byte) (int, error) {
	c.Header().Del("Set-Cookie")
	return c.ResponseWriter.Write(b)
}

func (c cookieGuard) Unwrap() http.ResponseWriter { return c.ResponseWriter }

type request struct {
	*http.Request
	w            http.ResponseWriter
	browserToken string
	principal    *auth.Principal
	status       int
	written      bool // the handler wrote the response itself
}

func (r *request) ctx() context.Context { return r.Context() }

// human requires a session.
func (r *request) human() (*auth.Principal, error) {
	if r.principal == nil {
		return nil, apierr.Unauthorized("unauthenticated", "you are not logged in").WithHint("Run: git pages login")
	}
	if !r.principal.IsHuman() {
		return nil, apierr.Forbidden("session_required", "this endpoint needs a login session, not a CI identity or project token")
	}
	return r.principal, nil
}

// admin requires a session of a server admin.
func (r *request) admin() (*auth.Principal, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	if p.Account.Role != accounts.RoleAdmin {
		return nil, apierr.Forbidden("admin_required", "only server admins can do this")
	}
	return p, nil
}

func (r *request) decode(v any) error { return httpjson.Decode(r.Request, v, 1<<20) }

// previewPath parses the pull/merge request number {name} of a preview.
func (r *request) previewPath(name string) (int, error) {
	n, err := strconv.Atoi(r.PathValue(name))
	if err != nil || n <= 0 {
		return 0, apierr.BadRequest("invalid_request", "%s must be a positive number", name)
	}
	return n, nil
}

func (r *request) intPath(name string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || n <= 0 {
		return 0, apierr.BadRequest("invalid_request", "%s must be a positive number", name)
	}
	return n, nil
}

type handlerFunc func(r *request) (any, error)

// wrap authenticates, runs the handler and writes JSON or an error.
func (a *API) wrap(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, hr *http.Request) {
		req := &request{Request: hr, w: w}
		p, err := a.authenticate(req)
		if err != nil {
			a.writeError(w, hr, err)
			return
		}
		// Do not authorize writes using an earlier permission snapshot.
		if p.IsHuman() && hr.Method != http.MethodGet && hr.Method != http.MethodHead {
			req.Request = hr.WithContext(perms.Live(hr.Context()))
		}
		req.principal = p
		out, err := h(req)
		if err != nil {
			a.writeError(w, hr, err)
			return
		}
		if req.written {
			return
		}
		status := req.status
		if status == 0 {
			status = http.StatusOK
		}
		if out == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// The session's responses hold its CSRF token.
		if status == http.StatusOK && hr.Method == http.MethodGet && !strings.HasPrefix(hr.URL.Path, "/api/v1/auth/") {
			httpjson.WriteCompressed(w, hr, out)
			return
		}
		writeJSON(w, status, out)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) { httpjson.Write(w, status, v) }

func (a *API) writeError(w http.ResponseWriter, r *http.Request, err error) {
	if e := a.clientError(r, err); e != nil {
		httpjson.WriteError(a.Log, w, r, e)
	}
}

// clientError is what the client learns about an error, or nil if the client is gone. It logs
// internal errors.
func (a *API) clientError(r *http.Request, err error) *apierr.Error {
	// An exceeded body limit wins over whatever error reading the truncated body caused.
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return apierr.TooLarge("upload_too_large", "upload is larger than %d bytes", mbe.Limit)
	}
	return httpjson.ClientError(a.Log, r, err)
}

func (a *API) healthz(w http.ResponseWriter, r *http.Request) {
	if err := a.Store.DB.PingContext(r.Context()); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = io.WriteString(w, "ok\n")
}

// onPublicHost serves the dashboard on the host of public_url only. The API also answers on the
// base domain and, in local HTTP mode, on IP addresses and single-label names; those get the text
// landing at the root and nothing else.
func (a *API) onPublicHost(ui http.Handler) http.Handler {
	public := hosts.Normalize(a.Cfg.PublicHost())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case hosts.Normalize(r.Host) == public:
			ui.ServeHTTP(w, r)
		case r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
			a.landing(w, r)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	})
}

func (a *API) landing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "forge-pages "+version.Get().Version+"\n\nThis server hosts static sites built by CI.\nUse the CLI: git pages login --server "+a.Cfg.PublicURL+"\n")
}

func (a *API) listForges(*request) (any, error) {
	out := []apitypes.Forge{}
	for _, f := range a.Cfg.Forges {
		out = append(out, apitypes.Forge{Host: f.Host, Type: f.Type, Login: f.LoginEnabled(), DeviceFlow: f.DeviceFlowEnabled(), OIDC: f.OIDCEnabled()})
	}
	return out, nil
}

func (a *API) serverInfo(r *request) (any, error) {
	unclaimed, err := a.Accounts.IsUnclaimed(r.ctx())
	if err != nil {
		return nil, err
	}
	return apitypes.ServerInfo{
		WebEnabled: a.Cfg.Web.Enabled, ManagedTLS: a.TLS != nil, PublicURL: a.Cfg.PublicURL, BaseDomain: a.Cfg.BaseDomain, Audience: a.Cfg.OIDC.Audience,
		Version: version.Get().Version, Unclaimed: unclaimed,
		DefaultAccess: apitypes.DefaultAccess{Production: a.Cfg.Access.Production.Default, Previews: a.Cfg.Access.Previews.Default},
	}, nil
}
