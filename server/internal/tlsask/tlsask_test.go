package tlsask

import (
	"context"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestExists(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p, err := st.CreateProject(ctx, db.CreateProjectParams{Forge: "f", ForgeRepoID: "1", RepoPath: "o/docs", NamespaceID: "1", NamespacePath: "o", Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertPreview(ctx, db.UpsertPreviewParams{ProjectID: p.ID, Number: 2}); err != nil {
		t.Fatal(err)
	}
	d, err := st.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "docs.tool.com", Challenge: "docs-test"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Exists(ctx, st, "pages.test", "docs.tool.com", nil); ok {
		t.Fatal("unverified domain approved for TLS")
	}
	now := int64(1)
	if _, err := st.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge}); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"pages.test": true, "docs.pages.test": true, "pr-2--docs.pages.test": true, "docs.tool.com": true, "Docs.Tool.Com.": true,
		"api.example": true, "pr-3--docs.pages.test": false, "nope.pages.test": false, "evil.com": false, "a.b.c.pages.test": false, "pr-2.docs.pages.test": false,
	} {
		if got, err := Exists(ctx, st, "pages.test", host, map[string]bool{"api.example": true}); got != want || err != nil {
			t.Errorf("Exists(%q) = %v, %v", host, got, err)
		}
	}
}
