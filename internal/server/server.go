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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/git-pages/git-pages/internal/accounts"
	"github.com/git-pages/git-pages/internal/api"
	"github.com/git-pages/git-pages/internal/auth"
	"github.com/git-pages/git-pages/internal/config"
	"github.com/git-pages/git-pages/internal/deploy"
	"github.com/git-pages/git-pages/internal/devseed"
	"github.com/git-pages/git-pages/internal/domains"
	"github.com/git-pages/git-pages/internal/forge"
	"github.com/git-pages/git-pages/internal/namespaces"
	"github.com/git-pages/git-pages/internal/oidc"
	"github.com/git-pages/git-pages/internal/perms"
	"github.com/git-pages/git-pages/internal/secretbox"
	"github.com/git-pages/git-pages/internal/serve"
	"github.com/git-pages/git-pages/internal/store"
	"github.com/git-pages/git-pages/internal/tlsask"
	"github.com/git-pages/git-pages/internal/version"
)

// Options inject dependencies for tests.
type Options struct {
	HTTPClient *http.Client     // for forge APIs, OAuth and OIDC discovery
	Resolver   domains.Resolver // DNS for custom domains
	Now        func() time.Time
}

// Server is a fully wired git-pages server.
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
	if cfg.Devseed.Kind != 0 && devseed.Apply == nil {
		return nil, errors.New("the server config has a devseed section, which only development builds (-tags devseed) accept; remove it")
	}
	for _, d := range []string{cfg.DataDir, filepath.Join(cfg.DataDir, "deployments"), filepath.Join(cfg.DataDir, "staging")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, fmt.Errorf("creating data dir: %w", err)
		}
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
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	forges := forge.NewRegistry(cfg, client)

	s := &Server{Cfg: cfg, Log: log, Store: st}
	s.Accounts = &accounts.Service{Store: st, Forges: forges, Box: box, Cfg: cfg, Log: log, Now: opts.Now, HTTPClient: client}
	s.Perms = &perms.Service{Accounts: s.Accounts, Forges: forges, Now: opts.Now}
	s.Domains = &domains.Service{Store: st, Cfg: cfg, Resolver: opts.Resolver, Log: log, Now: opts.Now}
	s.Namespaces = &namespaces.Service{Store: st, Forges: forges, Accounts: s.Accounts, Log: log, Now: opts.Now}
	s.Deploy = &deploy.Service{Store: st, Cfg: cfg, Namespaces: s.Namespaces, Domains: s.Domains, Log: log, Now: opts.Now}
	s.Namespaces.Projects = s.Deploy
	s.Accounts.Namespaces = s.Namespaces
	s.Verifier = oidc.NewVerifier(cfg, client)
	if opts.Now != nil {
		s.Verifier.SetClock(opts.Now)
	}

	a := &api.API{
		Cfg: cfg, Store: st, Accounts: s.Accounts, Perms: s.Perms, Namespaces: s.Namespaces, Deploy: s.Deploy,
		Domains: s.Domains, Forges: forges, Log: log, Now: opts.Now,
		Auth: &auth.Authenticator{Accounts: s.Accounts, Forges: forges, Verifier: s.Verifier, Store: st, Now: opts.Now},
	}
	apiHosts := map[string]bool{}
	if h := serve.NormalizeHost(cfg.PublicHost()); h != "" {
		apiHosts[h] = true
	}
	s.Public = logRequests(log, &serve.Handler{
		Store: st, DataDir: cfg.DataDir, BaseDomain: cfg.BaseDomain, APIHosts: apiHosts, API: a.Handler(), Log: log,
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
	s.Log.Info("starting git-pages", "version", version.Get().Version, "listen", cfg.Listen, "internal", cfg.InternalListen,
		"public_url", cfg.PublicURL, "base_domain", cfg.BaseDomain, "data_dir", cfg.DataDir, "forges", len(cfg.Forges))
	if !strings.HasPrefix(cfg.InternalListen, "127.") && !strings.HasPrefix(cfg.InternalListen, "localhost:") && !strings.HasPrefix(cfg.InternalListen, "[::1]") {
		s.Log.Info("internal listener is not bound to loopback; make sure it is not reachable from outside", "internal_listen", cfg.InternalListen)
	}
	public := &http.Server{Addr: cfg.Listen, Handler: s.Public, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second}
	internal := &http.Server{Addr: cfg.InternalListen, Handler: s.Internal, ReadHeaderTimeout: 5 * time.Second}

	errc := make(chan error, 2)
	go func() { errc <- listen(public, "public") }()
	go func() { errc <- listen(internal, "internal") }()

	jobs, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	s.Accounts.WarnIfUnclaimed(ctx)
	go every(jobs, 10*time.Minute, false, func(ctx context.Context) { s.Accounts.WarnIfUnclaimed(ctx) })
	go every(jobs, cfg.GC.Interval.D(), true, func(ctx context.Context) { s.gc(ctx) })
	go every(jobs, cfg.Domains.RecheckInterval.D(), false, s.Domains.RecheckAll)
	go every(jobs, 24*time.Hour, true, s.Namespaces.RefreshGitLab)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	s.Log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = internal.Shutdown(sctx)
	return public.Shutdown(sctx)
}

func listen(srv *http.Server, name string) error {
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("%s listener %s: %w", name, srv.Addr, err)
	}
	return nil
}

func (s *Server) gc(ctx context.Context) {
	s.Deploy.GC(ctx)
	now := time.Now().Unix()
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

// Backup writes a consistent snapshot: <dir>/git-pages.db (VACUUM INTO) and <dir>/deployments/.
func Backup(ctx context.Context, cfg *config.Server, dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "deployments"), 0o750); err != nil {
		return err
	}
	dbPath := filepath.Join(dir, store.FileName)
	if _, err := os.Stat(dbPath); err == nil {
		return fmt.Errorf("%s already exists", dbPath)
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Backup(ctx, dbPath); err != nil {
		return fmt.Errorf("snapshotting database: %w", err)
	}
	// Deployments are immutable once activated, so copying them after the snapshot is consistent:
	// every deployment referenced by the snapshot exists (newer ones are simply extra).
	ids, err := st.ListDeploymentIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		src := serve.DeploymentDir(cfg.DataDir, id)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyTree(src, filepath.Join(dir, "deployments", filepath.Base(src))); err != nil {
			return fmt.Errorf("copying deployment %d: %w", id, err)
		}
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p) //nolint:gosec // G122: the data dir is the server's own; deployments never contain links
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
