package deploy

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestRemoveOrphanRechecksDeployment(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := Service{Store: st, Sites: sitestore.New(dir), Now: time.Now}
	project, err := st.CreateProject(ctx, db.CreateProjectParams{
		Forge: "forge.example", ForgeRepoID: "1", RepoPath: "alice/docs", NamespaceID: "1",
		NamespacePath: "alice", Name: "docs-alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.ReserveDeploymentID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	path := s.Sites.Dir(id)
	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDeployment(ctx, db.CreateDeploymentParams{ID: id, ProjectID: project.ID, Environment: "production"}); err != nil {
		t.Fatal(err)
	}
	// GC could have listed IDs before the row appeared.
	if err := s.removeOrphan(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("GC removed a deployment with a database row: %v", err)
	}
	if err := st.DeleteDeployment(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.removeOrphan(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("GC kept a deployment without a database row: %v", err)
	}
}
