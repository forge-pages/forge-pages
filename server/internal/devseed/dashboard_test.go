//go:build devseed

package devseed

import (
	"log/slog"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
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
    identities: [{ forge: fakeforge, user_id: "1", username: alice }]
  - name: carol
    identities: [{ forge: fakeforge, user_id: "3", username: carol }]
namespaces:
  - { forge: fakeforge, id: "100", path: acme, members: [fakeforge/alice, fakeforge/carol] }
  - { forge: gitlab.example, id: "502", path: acme/web team/ops }
projects:
  - { forge: fakeforge, id: "2001", name: demo, namespace: acme, namespace_id: "100", pending_pr: 42 }
  - { forge: gitlab.example, id: "600", name: handbook, namespace: acme/web team/ops, namespace_id: "502", production_access: private }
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
	handbook, err := st.GetProjectByName(ctx, "handbook")
	if err != nil || handbook.RepoPath != "acme/web team/ops/handbook" || handbook.NamespacePath != "acme/web team/ops" {
		t.Fatalf("nested group project %+v, %v", handbook, err)
	}
	if policies, err := st.ListProjectAccessPolicies(ctx, handbook.ID); err != nil || len(policies) != 1 || policies[0].Target != "production" || policies[0].Mode != "private" {
		t.Fatalf("private production: %+v, %v", policies, err)
	}
	ns, err := st.GetNamespaceByPath(ctx, db.GetNamespaceByPathParams{Forge: "fakeforge", Path: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if members, err := st.ListNamespaceMembersOf(ctx, ns.ID); err != nil || len(members) != 2 {
		t.Fatalf("acme members %+v, %v", members, err)
	}
	var bad yaml.Node
	if err := yaml.Unmarshal([]byte(`projects: [{ forge: fakeforge, id: "9", name: x, namespace: acme, namespace_id: "100", production_access: password }]`), &bad); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, st, &bad, slog.Default()); err == nil {
		t.Fatal("a password production was seeded without a password")
	}
	var count int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE expires_at-created_at = 3600").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expiring sessions: %d, %v", count, err)
	}
}
