package namespaces

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestGitLabRefreshKeepsPrivateNamespaceEnabled(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	account, err := st.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	const host = "gitlab.example"
	_, err = st.UpsertNamespace(ctx, db.UpsertNamespaceParams{
		Forge: host, ForgeNamespaceID: "123", Path: "docs", Kind: forge.KindOrg, EnabledBy: &account.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	var public atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !public.Load() {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"id":123,"full_path":"docs"}`)
	}))
	defer api.Close()
	allowlist := &Allowlist{
		Store:  st,
		Forges: forge.Registry{host: forge.New(config.Forge{Host: host, Type: config.ForgeGitLab, APIURL: api.URL}, api.Client())},
	}
	s := New(allowlist, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	check := func(id, path string, want bool) {
		t.Helper()
		if got, err := s.Allowed(ctx, host, id, path); err != nil || got != want {
			t.Fatalf("namespace %s (%s) allowed = %v, want %v: %v", path, id, got, want, err)
		}
	}
	check("456", "docs/web", true)
	if err := st.DeleteAccount(ctx, account.ID); err != nil {
		t.Fatal(err)
	}
	s.RefreshGitLab(ctx)
	check("123", "docs", true)
	check("456", "docs/web", false)

	public.Store(true)
	s.RefreshGitLab(ctx)
	check("456", "docs/web", true)
}
