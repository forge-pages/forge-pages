package managedtls

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider/acmetest"
)

func TestPreviewInventoryWithPebble(t *testing.T) {
	const base = "pages.example.test"
	env := acmetest.New(t, base)
	initial := env.Porkbun.Records()
	dir := t.TempDir()
	cfg, err := config.Parse(fmt.Appendf(nil, `
public_url: https://%s
base_domain: %s
listen: %s
data_dir: %s
tls:
  email: admin@example.com
  porkbun: {zone: %s, api_key: %s, secret_api_key: %s}
`, base, base, env.HTTP.Addr(), dir, base, acmetest.APIKey, acmetest.SecretAPIKey))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sites := sitestore.New(dir)
	if err := sites.Init(); err != nil {
		t.Fatal(err)
	}
	m, err := Open(cfg, st, sites, slog.Default(), time.Now, env.Endpoints())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := &http.Server{Handler: m.HTTPChallengeHandler(http.NotFoundHandler()), ReadHeaderTimeout: time.Second * 5}
	go func() { _ = h.Serve(env.HTTP) }()
	defer h.Close()
	first, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); m.Run(first) }()
	defer func() { stop(); <-done }()
	if err := m.CheckProject(ctx, "docs"); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProject(ctx, db.CreateProjectParams{Forge: "fake", ForgeRepoID: "123", Name: "docs", ProductionBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: p.Name}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RequirePreviewWildcard(ctx, p.StableID); err != nil {
		t.Fatal(err)
	}
	m.Changed()
	for _, preview := range []bool{false, true, true, true} {
		if err := m.WaitProject(ctx, "docs", preview, nil); err != nil {
			t.Fatal(err)
		}
	}
	for !m.Ready(base) {
		select {
		case <-ctx.Done():
			t.Fatalf("base not ready: %+v", m.Inventory())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if orders := env.Orders(); len(orders) != 3 {
		t.Fatalf("expected one order per certificate, got %+v", orders)
	}

	// Reopen the same installation. Readiness must precede any network work.
	stop()
	<-done
	restarted, err := Open(cfg, st, sites, slog.Default(), time.Now, env.Endpoints())
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !restarted.ProjectReady(ctx, p.Name, true) || !restarted.Ready(base) {
		t.Fatalf("restart lost coverage: %+v", restarted.Inventory())
	}
	if err := st.Tx(ctx, func(q *db.Queries) error { return store.DeleteProject(ctx, q, p.ID, time.Now().Unix()) }); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { defer close(finished); restarted.Run(ctx) }()
	defer func() { cancel(); <-finished }()
	for {
		jobs, err := st.ListCleanups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("cleanup stuck: %+v", jobs)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if restarted.ProjectReady(ctx, p.Name, true) || !restarted.Ready(base) || len(env.Orders()) != 3 || !slices.Equal(initial, env.Porkbun.Records()) {
		t.Fatalf("after deletion: inventory=%+v orders=%+v DNS=%v", restarted.Inventory(), env.Orders(), env.Porkbun.Records())
	}
}
