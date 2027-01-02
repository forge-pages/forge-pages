package perms

import (
	"context"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// A live check never answers from the cache, even while a read that began earlier keeps filling it.
func TestLiveIgnoresConcurrentCaching(t *testing.T) {
	// No forge is configured, so only the cache could grant anything.
	s := New(&creds.Service{Cfg: &config.Server{}}, time.Now)
	acc, r := db.Account{ID: 1}, Repo{Forge: "forge", RepoID: "7"}
	s.cache.Set(key{1, "forge", "7"}, forge.Admin)
	if res, err := s.Of(t.Context(), acc, r); err != nil || res.Permission != forge.Admin {
		t.Fatalf("a read got %v, %v; want the cached permission", res.Permission, err)
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			s.cache.Set(key{1, "forge", "7"}, forge.Admin)
		}
	}()
	defer func() { stop(); <-done }()
	live := Live(t.Context())
	for range 20000 {
		if res, err := s.Of(live, acc, r); err == nil || res.Permission != forge.None {
			t.Fatalf("a live check got %v from the cache", res.Permission)
		}
	}
	if out := s.OfAll(live, acc, []Repo{r}); out[0].Err == nil || out[0].Permission != forge.None {
		t.Fatalf("live checks got %v from the cache", out[0].Permission)
	}
	acc.Role = accounts.RoleAdmin
	if res, err := s.Of(live, acc, r); err != nil || res.Permission != forge.Admin {
		t.Fatalf("a server admin got %v, %v", res.Permission, err)
	}
}
