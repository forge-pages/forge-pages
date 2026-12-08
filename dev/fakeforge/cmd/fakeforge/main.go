// Command fakeforge runs the in-repo fake forge for local development.
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	addr := flag.String("addr", env("FAKEFORGE_ADDR", ":9000"), "listen address")
	issuer := flag.String("issuer", env("FAKEFORGE_ISSUER", "http://localhost:9000"), "external base URL (OIDC issuer)")
	webURL := flag.String("web-url", env("FAKEFORGE_WEB_URL", ""), "base URL for browser login pages (default: the issuer)")
	cfg := flag.String("config", env("FAKEFORGE_CONFIG", ""), "seed file (users, orgs, repos); default: the embedded dev/fakeforge/seed.yml")
	auto := flag.String("auto-approve", env("FAKEFORGE_AUTO_APPROVE", ""), "approve browser logins as this user without asking")
	flag.Parse()

	st := fakeforge.DefaultState()
	if *cfg != "" {
		var err error
		if st, err = fakeforge.LoadState(*cfg); err != nil {
			slog.Error("loading config", "err", err)
			os.Exit(1)
		}
	}
	s, err := fakeforge.New(*issuer, st)
	if err != nil {
		slog.Error("starting", "err", err)
		os.Exit(1)
	}
	s.AutoApprove = *auto
	s.WebURL = *webURL
	slog.Info("fakeforge listening", "addr", *addr, "issuer", *issuer)
	srv := &http.Server{Addr: *addr, Handler: s, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
