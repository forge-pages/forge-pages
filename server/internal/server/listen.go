package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/version"
)

// Paths of the private listener.
const (
	HealthPath    = "/healthz"
	TLSStatusPath = "/tls/status" // GET: apitypes.TLSInventory
)

// shutdownTimeout bounds how long a shutdown waits for requests in progress.
const shutdownTimeout = 30 * time.Second

// Listeners are the bound sockets Serve runs on.
type Listeners struct {
	HTTP     net.Listener // the API and sites in local HTTP mode, otherwise ACME challenges and redirects
	HTTPS    net.Listener // the API and sites; nil in local HTTP mode
	Internal net.Listener // health and diagnostics, never published
}

func (l Listeners) close() {
	for _, ln := range []net.Listener{l.HTTP, l.HTTPS, l.Internal} {
		if ln != nil {
			_ = ln.Close()
		}
	}
}

// certificates is what the listeners need to terminate HTTPS.
type certificates interface {
	// GetCertificate selects a loaded certificate. It never requests one and fails for names
	// without coverage.
	GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error)
	// HTTPChallengeHandler answers active HTTP-01 challenges and passes other requests to next.
	HTTPChallengeHandler(next http.Handler) http.Handler
}

// internalHandler serves the private listener. It stays usable when the API has no certificate.
func (s *Server) internalHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET "+HealthPath, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	m.HandleFunc("GET "+TLSStatusPath, func(w http.ResponseWriter, _ *http.Request) {
		var inv apitypes.TLSInventory // empty in local HTTP mode
		if s.tls != nil {
			inv = s.tls.Inventory()
		}
		if inv.Certificates == nil {
			inv.Certificates = []apitypes.TLSStatus{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(inv)
	})
	return m
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	var (
		lc  net.ListenConfig
		l   Listeners
		err error
	)
	defer func() { l.close() }()
	if l.Internal, err = lc.Listen(ctx, "tcp", s.Cfg.InternalListen); err != nil {
		return fmt.Errorf("internal listener %s: %w", s.Cfg.InternalListen, err)
	}
	if l.HTTP, err = lc.Listen(ctx, "tcp", s.Cfg.Listen); err != nil {
		return fmt.Errorf("http listener %s: %w", s.Cfg.Listen, err)
	}
	if s.tls != nil {
		if l.HTTPS, err = lc.Listen(ctx, "tcp", s.Cfg.HTTPSListen); err != nil {
			return fmt.Errorf("https listener %s: %w", s.Cfg.HTTPSListen, err)
		}
	}
	return s.Serve(ctx, l)
}

// Serve runs the server on already bound listeners until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, l Listeners) error {
	defer l.close()
	if (s.tls == nil) != (l.HTTPS == nil) {
		return errors.New("an https listener is required exactly when the server manages TLS")
	}
	cfg := s.Cfg
	attrs := []any{
		"version", version.Get().Version, "listen", l.HTTP.Addr().String(), "internal", l.Internal.Addr().String(),
		"public_url", cfg.PublicURL, "base_domain", cfg.BaseDomain, "data_dir", cfg.DataDir, "forges", len(cfg.Forges),
	}
	if l.HTTPS != nil {
		attrs = append(attrs, "https_listen", l.HTTPS.Addr().String())
	}
	s.Log.Info("starting forge-pages", attrs...)
	if a, ok := l.Internal.Addr().(*net.TCPAddr); ok && !a.IP.IsLoopback() {
		s.Log.Info("internal listener is not bound to loopback; make sure it is not reachable from outside", "internal_listen", a.String())
	}

	errorLog := stdlog.New(&serverErrors{log: s.Log}, "", 0)
	internal := &http.Server{Handler: s.Internal, ReadHeaderTimeout: 5 * time.Second, ErrorLog: errorLog}
	public := &http.Server{Handler: s.Public, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second, ErrorLog: errorLog}
	servers := []servingServer{internal, public}
	errc := make(chan error, 4)
	if l.HTTPS != nil && cfg.TLS.HTTP3 {
		addr := l.HTTPS.Addr().String()
		udp, err := new(net.ListenConfig).ListenPacket(ctx, "udp", addr)
		if err != nil {
			return fmt.Errorf("http3 listener %s: %w", addr, err)
		}
		defer udp.Close()
		h3 := &http3.Server{
			Handler: s.Public, Logger: s.Log,
			TLSConfig: &tls.Config{GetCertificate: s.tls.GetCertificate, MinVersion: tls.VersionTLS13},
			// The API accepts writes, so reject replayable early data.
			QUICConfig:        &quic.Config{Allow0RTT: false},
			ReadHeaderTimeout: public.ReadHeaderTimeout, IdleTimeout: public.IdleTimeout,
		}
		servers = append(servers, h3)
		go func() { errc <- serveError("http3", h3.Serve(udp)) }()
		// The externally reachable port can differ from the bound port in Compose.
		port := publicPort(cfg.PublicHost())
		if port == "" {
			port = "443"
		}
		altSvc := fmt.Sprintf(`h3=":%s"; ma=86400`, port)
		public.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Alt-Svc", altSvc)
			s.Public.ServeHTTP(w, r)
		})
	}
	go func() { errc <- serveError("internal", internal.Serve(l.Internal)) }()
	if l.HTTPS == nil {
		go func() { errc <- serveError("http", public.Serve(l.HTTP)) }()
	} else {
		// The plain listener only redirects, so nothing it reads is large or slow.
		plain := &http.Server{
			Handler: s.Plain, ReadHeaderTimeout: 15 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second,
			IdleTimeout: 60 * time.Second, ErrorLog: errorLog,
		}
		public.TLSConfig = &tls.Config{
			GetCertificate: s.tls.GetCertificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"},
		}
		servers = append(servers, plain)
		go func() { errc <- serveError("http", plain.Serve(l.HTTP)) }()
		go func() { errc <- serveError("https", public.ServeTLS(l.HTTPS, "", "")) }()
	}

	jobs, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	var workers sync.WaitGroup
	if s.tls != nil {
		// Certificates are requested only once the challenge listener accepts connections.
		workers.Go(func() { s.tls.Run(jobs) })
	}
	s.Accounts.WarnIfUnclaimed(ctx)
	workers.Go(func() {
		every(jobs, 10*time.Minute, false, func(ctx context.Context) { s.Accounts.WarnIfUnclaimed(ctx) })
	})
	workers.Go(func() { every(jobs, cfg.GC.Interval.D(), true, func(ctx context.Context) { s.gc(ctx) }) })
	workers.Go(func() { every(jobs, cfg.Domains.RecheckInterval.D(), false, s.Domains.RecheckAll) })
	workers.Go(func() { every(jobs, 24*time.Hour, true, s.Namespaces.RefreshGitLab) })

	var err error
	select {
	case err = <-errc:
	case <-ctx.Done():
	}
	s.Log.Info("shutting down")
	// This also ends the deployments waiting for a certificate.
	stopJobs()
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return errors.Join(err, shutdown(sctx, servers), waitFor(sctx, &workers))
}

type servingServer interface {
	Shutdown(context.Context) error
	Close() error
}

// shutdown stops all servers at once and cuts the connections still open when ctx ends.
func shutdown(ctx context.Context, servers []servingServer) error {
	errs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		wg.Go(func() {
			if errs[i] = srv.Shutdown(ctx); errs[i] != nil {
				_ = srv.Close()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// waitFor waits for background workers to finish using the database.
func waitFor(ctx context.Context, wg *sync.WaitGroup) error {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.New("background workers did not stop in time")
	}
}

// publicPort is the port in public_url's host[:port], or "" for the default.
func publicPort(host string) string {
	_, port, err := net.SplitHostPort(host)
	if err != nil {
		return ""
	}
	return port
}

func serveError(name string, err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("%s listener: %w", name, err)
}

// serverErrors passes net/http's own messages to the structured log. Failed handshakes are
// everyday noise on a public port: scanners, and clients asking for names without coverage.
type serverErrors struct{ log *slog.Logger }

func (e *serverErrors) Write(p []byte) (int, error) {
	level := slog.LevelWarn
	if bytes.Contains(p, []byte("TLS handshake error")) {
		level = slog.LevelDebug
	}
	e.log.Log(context.Background(), level, string(bytes.TrimSpace(p)))
	return len(p), nil
}
