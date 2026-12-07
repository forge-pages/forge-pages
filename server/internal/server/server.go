// Package server wires the services together and runs the public and internal listeners
// and the background jobs.
package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/version"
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
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/serve"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/tlsask"
)

// Options inject dependencies for tests. Zero values select the production defaults.
type Options struct {
	HTTPClient *http.Client     // for forge APIs, OAuth and OIDC discovery
	Resolver   domains.Resolver // DNS for custom domains
	Now        func() time.Time
}

func (o Options) withDefaults() Options {
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{Timeout: 20 * time.Second}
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

	Public   http.Handler
	Internal http.Handler

	now func() time.Time
}

// NewLogger builds the logger from the config.
func NewLogger(cfg *config.Server, w io.Writer) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(strings.ToUpper(cfg.Log.Level)))
	opts := &slog.HandlerOptions{Level: lvl}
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
	client, now := opts.HTTPClient, opts.Now
	forges := forge.NewRegistry(cfg, client)

	// Construction order follows the dependencies; nothing is patched in afterwards.
	s := &Server{Cfg: cfg, Log: log, Store: st, now: now}
	credentials := &creds.Service{Store: st, Cfg: cfg, Forges: forges, Box: box, HTTPClient: client, Now: now}
	s.Perms = perms.New(credentials, now)
	observer := &projects.Observer{Store: st, Log: log, Now: now}
	allowlist := &namespaces.Allowlist{Store: st, Forges: forges}
	s.Domains = &domains.Service{Store: st, Cfg: cfg, Resolver: opts.Resolver, Log: log, Now: now}
	s.Deploy = &deploy.Service{Store: st, Sites: sites, Cfg: cfg, Namespaces: allowlist, Domains: s.Domains, Log: log, Now: now}
	s.Namespaces = namespaces.New(allowlist, credentials, s.Deploy, log, now)
	s.Accounts = &accounts.Service{
		Store: st, Creds: credentials, Box: box, Cfg: cfg, Namespaces: s.Namespaces, OnChange: s.Perms.Invalidate,
		Log: log, Now: now, HTTPClient: client,
	}
	s.Verifier = oidc.NewVerifier(cfg, client, now)

	a := &api.API{
		Cfg: cfg, Store: st, Accounts: s.Accounts, Perms: s.Perms, Observer: observer, Namespaces: s.Namespaces,
		Deploy: s.Deploy, Domains: s.Domains, Log: log, Now: now,
		Tokens: &deploytokens.Service{Store: st, Creds: credentials, Perms: s.Perms, Observer: observer, Now: now},
		Auth:   &auth.Authenticator{Accounts: s.Accounts, Creds: credentials, Forges: forges, Verifier: s.Verifier, Store: st, Now: now},
	}
	apiHosts := map[string]bool{}
	if h := hosts.Normalize(cfg.PublicHost()); h != "" {
		apiHosts[h] = true
	}
	s.Public = logRequests(log, &serve.Handler{
		Store: st, Sites: sites, BaseDomain: cfg.BaseDomain, APIHosts: apiHosts, API: a.Handler(), Log: log,
	})

	internal := http.NewServeMux()
	internal.Handle("GET /tls/ask", &tlsask.Handler{Store: st, BaseDomain: cfg.BaseDomain, Extra: apiHosts, Log: log})
	internal.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	s.Internal = internal
	return s, nil
}

// Close closes the database.
func (s *Server) Close() error { return s.Store.Close() }

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	cfg := s.Cfg
	lc := net.ListenConfig{}
	publicListener, err := lc.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("public listener %s: %w", cfg.Listen, err)
	}
	defer publicListener.Close()
	internalListener, err := lc.Listen(ctx, "tcp", cfg.InternalListen)
	if err != nil {
		return fmt.Errorf("internal listener %s: %w", cfg.InternalListen, err)
	}
	defer internalListener.Close()
	return s.Serve(ctx, publicListener, internalListener)
}

// Serve runs the server on already bound public and internal listeners.
func (s *Server) Serve(ctx context.Context, publicListener, internalListener net.Listener) error {
	cfg := s.Cfg
	s.Log.Info("starting forge-pages", "version", version.Get().Version, "listen", cfg.Listen, "internal", cfg.InternalListen,
		"public_url", cfg.PublicURL, "base_domain", cfg.BaseDomain, "data_dir", cfg.DataDir, "forges", len(cfg.Forges))
	if !strings.HasPrefix(cfg.InternalListen, "127.") && !strings.HasPrefix(cfg.InternalListen, "localhost:") && !strings.HasPrefix(cfg.InternalListen, "[::1]") {
		s.Log.Info("internal listener is not bound to loopback; make sure it is not reachable from outside", "internal_listen", cfg.InternalListen)
	}
	public := &http.Server{Addr: cfg.Listen, Handler: s.Public, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second}
	internal := &http.Server{Addr: cfg.InternalListen, Handler: s.Internal, ReadHeaderTimeout: 5 * time.Second}

	errc := make(chan error, 2)
	go func() { errc <- serveListener(public, publicListener, "public") }()
	go func() { errc <- serveListener(internal, internalListener, "internal") }()

	jobs, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	s.Accounts.WarnIfUnclaimed(ctx)
	go every(jobs, 10*time.Minute, false, func(ctx context.Context) { s.Accounts.WarnIfUnclaimed(ctx) })
	go every(jobs, cfg.GC.Interval.D(), true, func(ctx context.Context) { s.gc(ctx) })
	go every(jobs, cfg.Domains.RecheckInterval.D(), false, s.Domains.RecheckAll)
	go every(jobs, 24*time.Hour, true, s.Namespaces.RefreshGitLab)

	var err error
	select {
	case err = <-errc:
	case <-ctx.Done():
	}
	stopJobs()
	s.Log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = internal.Shutdown(sctx)
	return errors.Join(err, public.Shutdown(sctx))
}

func serveListener(srv *http.Server, listener net.Listener, name string) error {
	if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("%s listener %s: %w", name, srv.Addr, err)
	}
	return nil
}

func (s *Server) gc(ctx context.Context) {
	s.Deploy.GC(ctx)
	now := s.now().Unix()
	if n, err := s.Store.DeleteExpiredSessions(ctx, now); err == nil && n > 0 {
		s.Log.Info("gc: expired sessions removed", "count", n)
	}
	_, _ = s.Store.DeleteExpiredLoginRequests(ctx, now)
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
