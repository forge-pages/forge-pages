// Package server wires the services together and runs the listeners and the background jobs.
package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/api"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/deploy"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/devseed"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/managedtls"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/repoaccess"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/serve"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
	"github.com/forge-pages/forge-pages/server/internal/viewer"
)

// Options inject dependencies for tests. Zero values select the production defaults.
type Options struct {
	HTTPClient *http.Client     // for forge APIs, OAuth and OIDC discovery
	Resolver   domains.Resolver // DNS for custom domains
	Now        func() time.Time
	// TLS replaces the managed certificates. Ignored in local HTTP mode, which has none.
	TLS TLSManager
}

func (o Options) withDefaults() Options {
	if o.HTTPClient == nil {
		// Lists ask a forge about many repositories at once. By default only two connections per host
		// would be kept for the next ones.
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConnsPerHost = 2 * creds.MaxLookups
		o.HTTPClient = &http.Client{Timeout: 20 * time.Second, Transport: t}
	}
	if o.Resolver == nil {
		o.Resolver = net.DefaultResolver
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Server is a fully wired forge-pages server.
type Server struct {
	Cfg        *config.Server
	Log        *slog.Logger
	Store      *store.Store
	Accounts   *accounts.Service
	Namespaces *namespaces.Service
	Deploy     *deploy.Service
	Domains    *domains.Service
	Perms      *perms.Service
	Verifier   *oidc.Verifier
	Access     *access.Service
	Viewer     *viewer.Service

	// Public serves the API and the sites: over HTTPS, or over HTTP in local HTTP mode.
	Public http.Handler
	// Plain answers port 80 when the server manages TLS. It's nil in local HTTP mode.
	Plain http.Handler
	// Internal is the private listener: health and diagnostics.
	Internal http.Handler

	tls TLSManager // nil in local HTTP mode
	now func() time.Time
}

// TLSManager is the managed certificate service, see managedtls.Manager.
type TLSManager interface {
	api.TLS
	deploy.TLS
	domains.TLS
	certificates
	// Load reads the stored certificates. It makes no network requests.
	Load(ctx context.Context) error
	// Run requests and renews certificates until ctx ends.
	Run(ctx context.Context)
	// Close releases the resources of a manager that never ran.
	Close(ctx context.Context) error
}

// openTLS returns the certificate service with the stored certificates loaded.
func openTLS(ctx context.Context, cfg *config.Server, st *store.Store, sites *sitestore.Store, log *slog.Logger, opts Options) (TLSManager, error) {
	m := opts.TLS
	if m == nil {
		opened, err := managedtls.Open(cfg, st, sites, log, opts.Now, tlsprovider.Endpoints{})
		if err != nil {
			return nil, err
		}
		m = opened
	}
	if err := m.Load(ctx); err != nil {
		return nil, errors.Join(err, m.Close(ctx))
	}
	return m, nil
}

// NewLogger builds the logger from the config.
func NewLogger(cfg *config.Server, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel()}
	if cfg.Log.Format == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// New opens the database and wires all services.
func New(ctx context.Context, cfg *config.Server, log *slog.Logger, opts Options) (*Server, error) {
	opts = opts.withDefaults()
	if cfg.Devseed.Kind != 0 && devseed.Apply == nil {
		return nil, errors.New("the server config has a devseed section, which only development builds (-tags devseed) accept; remove it")
	}
	sites := sitestore.New(cfg.DataDir)
	if err := sites.Init(); err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if cfg.Devseed.Kind != 0 {
		if err := devseed.Apply(ctx, st, &cfg.Devseed, log); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	// Previews from before managed TLS need their project's wildcard without another deploy.
	if _, err := st.RequireActivePreviewWildcards(ctx, opts.Now().Add(-cfg.Previews.TTL.D()).Unix()); err != nil {
		_ = st.Close()
		return nil, err
	}
	key := cfg.EncryptionKeyBytes()
	if key == nil {
		// Without OAuth login nothing long-lived is encrypted; pending logins can use an ephemeral key.
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	box, err := secretbox.New(key)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	// Viewer OAuth tokens are sealed with a key of their own, derived from the same secret.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("forge-pages viewer oauth tokens"))
	viewerBox, err := secretbox.New(mac.Sum(nil))
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	client, now := opts.HTTPClient, opts.Now
	forges := forge.NewRegistry(cfg, client)

	// Construction order follows the dependencies; nothing is patched in afterwards.
	s := &Server{Cfg: cfg, Log: log, Store: st, now: now}
	local := cfg.LocalHTTP()
	if !local {
		if s.tls, err = openTLS(ctx, cfg, st, sites, log, opts); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	credentials := &creds.Service{Store: st, Cfg: cfg, Forges: forges, Box: box, HTTPClient: client, Now: now, Log: log}
	s.Perms = perms.New(credentials, now)
	observer := &projects.Observer{Store: st, Log: log, Now: now}
	allowlist := &namespaces.Allowlist{Store: st, Forges: forges}
	s.Domains = &domains.Service{Store: st, Cfg: cfg, Resolver: opts.Resolver, Log: log, Now: now}
	s.Access = &access.Service{Store: st, Cfg: cfg, Log: log, Now: now}
	s.Deploy = &deploy.Service{Store: st, Sites: sites, Cfg: cfg, Namespaces: allowlist, Domains: s.Domains, Access: s.Access, Log: log, Now: now}
	if !local { // a nil TLSManager in another interface type would not be nil
		s.Domains.TLS, s.Deploy.TLS = s.tls, s.tls
	}
	s.Namespaces = namespaces.New(allowlist, credentials, s.Deploy, log, now)
	s.Accounts = &accounts.Service{
		Store: st, Creds: credentials, Box: box, Cfg: cfg, Namespaces: s.Namespaces, OnChange: s.Perms.Invalidate,
		Log: log, Now: now, HTTPClient: client, Starts: accounts.NewStartLimiter(now),
	}
	s.Verifier = oidc.NewVerifier(cfg, client, now)

	authn := &auth.Authenticator{Accounts: s.Accounts, Creds: credentials, Forges: forges, Verifier: s.Verifier, Store: st, Now: now}
	s.Viewer = viewer.New(viewer.Service{
		Store: st, Cfg: cfg, Access: s.Access, Forges: forges, Box: viewerBox, HTTPClient: client, Tokens: authn, Log: log, Now: now,
	})
	repos := &repoaccess.Service{Store: st, Creds: credentials, Perms: s.Perms, Observer: observer}
	a := &api.API{
		Cfg: cfg, Store: st, Accounts: s.Accounts, Perms: s.Perms, Observer: observer, Namespaces: s.Namespaces,
		Deploy: s.Deploy, Domains: s.Domains, Access: s.Access, Viewer: s.Viewer, Forges: forges, Log: log, Now: now,
		Tokens: &deploytokens.Service{Store: st, Repos: repos, Log: log, Now: now},
		Repos:  repos,
		Auth:   authn,
	}
	if !local {
		a.TLS = s.tls
	}
	apiHosts := map[string]bool{}
	if h := hosts.Normalize(cfg.PublicHost()); h != "" {
		apiHosts[h] = true
	}
	s.Public = logRequests(log, &serve.Handler{
		Store: st, Sites: sites, Domains: s.Domains, BaseDomain: cfg.BaseDomain, Scheme: cfg.PublicScheme(), APIHosts: apiHosts,
		LocalHTTP: local, API: a.Handler(), Guard: s.Viewer, Log: log,
	})
	if !local {
		// Challenges are answered before logging, which would record their tokens.
		s.Plain = s.tls.HTTPChallengeHandler(logRequests(log, &serve.HTTPSRedirect{
			Store: st, BaseDomain: cfg.BaseDomain, APIHosts: apiHosts, Port: publicPort(cfg.PublicHost()), Ready: s.tls.Ready, Log: log,
		}))
	}
	s.Internal = s.internalHandler()
	return s, nil
}

// Close releases the certificate service and closes the database.
func (s *Server) Close() error {
	var err error
	if s.tls != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		err = s.tls.Close(ctx)
	}
	return errors.Join(err, s.Store.Close())
}

func (s *Server) gc(ctx context.Context) {
	s.Deploy.GC(ctx)
	s.Access.GC(ctx)
	s.Viewer.GC(ctx)
	now := s.now().Unix()
	// Expiry keeps the account's forge credentials (spec 2.1): project tokens of private repositories and
	// the path checks of private GitLab groups still need them.
	if n, err := s.Store.DeleteExpiredSessions(ctx, now); err == nil && n > 0 {
		s.Log.Info("gc: expired sessions removed", "count", n)
	}
	_, _ = s.Store.DeleteExpiredLoginRequests(ctx, now)
	_ = s.Store.DeleteExpiredBrowserLogins(ctx, now)
	_, _ = s.Store.DeleteStaleInvites(ctx, now-30*24*3600)
}

func every(ctx context.Context, d time.Duration, now bool, fn func(context.Context)) {
	if now {
		fn(ctx)
	}
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn(ctx)
		}
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func logRequests(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		h.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" {
			return
		}
		log.Debug("request", "host", r.Host, "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"bytes", rec.bytes, "duration", time.Since(start).Round(time.Microsecond))
	})
}
