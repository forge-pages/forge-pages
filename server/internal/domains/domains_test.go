package domains

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

type slowDNS struct{}

func (slowDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if name == "_forge-pages.slow.example" {
		<-ctx.Done()
	}
	return nil, ctx.Err()
}

func (slowDNS) LookupCNAME(context.Context, string) (string, error) {
	return "docs.pages.test.", nil
}

func (slowDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return nil, nil
}

func TestDeployChecksContinueAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		st, err := store.Open(ctx, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		p, err := st.CreateProject(ctx, db.CreateProjectParams{Forge: "fakeforge", ForgeRepoID: "42", Name: "docs"})
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Defaults()
		cfg.BaseDomain = "pages.test"
		s := Service{Store: st, Cfg: cfg, Resolver: slowDNS{}, Log: slog.Default(), Now: time.Now}
		notes, err := s.Apply(ctx, p, []string{"pages.test", "slow.example", "fast.example"}, nil)
		if err != nil || len(notes) != 3 || !strings.Contains(notes[0], "ignored") ||
			!strings.Contains(notes[1], "could not check DNS for slow.example") ||
			!strings.Contains(notes[2], "Add TXT _forge-pages.fast.example") {
			t.Fatalf("deploy notes: %q, err: %v", notes, err)
		}
	})
}
