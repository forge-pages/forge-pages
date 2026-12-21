//go:build devseed

package devseed

import (
	"log/slog"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/server/internal/store"
)

func TestDashboardSeedIsIdempotent(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var section yaml.Node
	if err := yaml.Unmarshal([]byte(`
accounts:
  - name: alice
    expiring_session: true
projects:
  - { forge: fakeforge, id: "2001", name: demo, namespace: acme, namespace_id: "100", pending_pr: 42 }
`), &section); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Apply(ctx, st, &section, slog.Default()); err != nil {
			t.Fatal(err)
		}
	}
	row, err := st.GetProjectByName(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	policies, err := st.ListProjectAccessPolicies(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 1 || policies[0].PreviewNumber != 42 || policies[0].PendingUntil == nil || policies[0].Mode != "private" {
		t.Fatalf("pending override: %+v", policies)
	}
	var count int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE expires_at-created_at = 3600").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expiring sessions: %d, %v", count, err)
	}
}
