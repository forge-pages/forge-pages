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
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/version"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/api"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/deploy"
	"github.com/forge-pages/forge-pages/server/internal/devseed"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/serve"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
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
	forges := forge.NewRegistry(cfg, client)

	s := &Server{Cfg: cfg, Log: log, Store: st, now: opts.Now}
	s.Accounts = &accounts.Service{Store: st, Forges: forges, Box: box, Cfg: cfg, Log: log, Now: opts.Now, HTTPClient: client}
	s.Perms = &perms.Service{Accounts: s.Accounts, Forges: forges, Now: opts.Now}
	s.Perms.OnRepo = func(ctx context.Context, forgeHost string, r forge.Repo) {
		now := opts.Now()
		ref := projects.RepoRef{Forge: forgeHost, RepoID: r.ID, RepoPath: r.Path, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath}
		if err := projects.Refresh(ctx, st.Queries, ref, now); err != nil {
			log.Warn("refreshing a project's repository", "forge", forgeHost, "repo", r.Path, "err", err)
		}
	}
	s.Domains = &domains.Service{Store: st, Cfg: cfg, Resolver: opts.Resolver, Log: log, Now: opts.Now}
	s.Namespaces = &namespaces.Service{Store: st, Forges: forges, Accounts: s.Accounts, Log: log, Now: opts.Now}
	s.Deploy = &deploy.Service{Store: st, Cfg: cfg, Namespaces: s.Namespaces, Domains: s.Domains, Log: log, Now: opts.Now}
	s.Namespaces.Projects = s.Deploy
	s.Accounts.Namespaces = s.Namespaces
	s.Verifier = oidc.NewVerifier(cfg, client, opts.Now)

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

// Backup writes a consistent snapshot: <dir>/forge-pages.db (VACUUM INTO) and <dir>/deployments/.
func Backup(ctx context.Context, cfg *config.Server, dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(dir, ".forge-pages-backup-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	// The immediate transaction blocks deployment and GC writes across processes.
	// In WAL mode VACUUM INTO can read the same frozen state on another connection.
	return st.Tx(ctx, func(q *db.Queries) error {
		dbPath := filepath.Join(dir, store.FileName)
		deployments := filepath.Join(dir, "deployments")
		for _, path := range []string{dbPath, deployments} {
			if _, err := os.Lstat(path); err == nil {
				return fmt.Errorf("%s already exists", path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}

		snapshot := filepath.Join(staging, store.FileName)
		if err := st.Backup(ctx, snapshot); err != nil {
			return fmt.Errorf("snapshotting database: %w", err)
		}
		ids, err := q.ListPublishedDeploymentIDs(ctx)
		if err != nil {
			return err
		}
		stagedDeployments := filepath.Join(staging, "deployments")
		if err := os.Mkdir(stagedDeployments, 0o750); err != nil {
			return err
		}
		for _, id := range ids {
			src := serve.DeploymentDir(cfg.DataDir, id)
			if err := copyTree(src, filepath.Join(stagedDeployments, filepath.Base(src))); err != nil {
				return fmt.Errorf("copying deployment %d: %w", id, err)
			}
		}
		if err := os.Rename(stagedDeployments, deployments); err != nil {
			return err
		}
		if err := os.Rename(snapshot, dbPath); err != nil {
			return errors.Join(err, os.RemoveAll(deployments))
		}
		return nil
	})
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
