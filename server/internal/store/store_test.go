package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestOpenMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := s.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: "admin", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.GetAccount(ctx, acc.ID)
	if err != nil || got.Name != "alice" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// foreign keys are on
	if _, err := s.CreateIdentity(ctx, db.CreateIdentityParams{AccountID: 999, Forge: "x", ForgeUserID: "1", Username: "u"}); err == nil {
		t.Fatal("expected foreign key violation")
	}
}

func TestLoginRequestCapacity(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	put := func(id string, at int64, want int64) {
		t.Helper()
		params := db.CreateLoginRequestParams{
			ID: id, Forge: "forge.example", Kind: "browser", CreatedAt: at, ExpiresAt: at + 60, MaxPending: 1,
		}
		if n, err := s.CreateLoginRequest(ctx, params); err != nil || n != want {
			t.Fatalf("insert %q: %d rows, want %d: %v", id, n, want, err)
		}
	}
	put("first", 1, 1)
	put("over capacity", 2, 0)
	put("after expiry", 61, 1)
}

func TestDeploymentSequenceMigratesExistingData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	initial, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.ExecContext(ctx, string(initial)); err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(ctx, `
		CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL DEFAULT (unixepoch()));
		INSERT INTO schema_migrations (version, name) VALUES (1, '0001_init.sql');
		INSERT INTO projects (id, forge, forge_repo_id, repo_path, namespace_id, namespace_path, name, created_at, updated_at)
		VALUES (1, 'example.org', '1', 'alice/docs', '1', 'alice', 'docs-alice', 1, 1);
		INSERT INTO deployments (id, project_id, environment, status, created_at) VALUES (9, 1, 'production', 'active', 1);
		UPDATE projects SET active_deployment_id = 9 WHERE id = 1;
	`)
	if err != nil {
		t.Fatal(err)
	}

	st, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	project, err := st.GetProject(ctx, 1)
	if err != nil || project.ActiveDeploymentID == nil || *project.ActiveDeploymentID != 9 {
		t.Fatalf("migration changed existing project: %+v, %v", project, err)
	}
	if d, err := st.GetDeployment(ctx, 9); err != nil || d.Ci != "" {
		t.Fatalf("migrated deployment: %+v, %v", d, err)
	}
	if err := st.DeleteDeployment(ctx, 9); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{10, 11} {
		got, err := st.ReserveDeploymentID(ctx)
		if err != nil || got != want {
			t.Fatalf("reserved ID %d, want %d: %v", got, want, err)
		}
	}
}

func TestIsUniqueViolation(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := db.CreateProjectParams{Forge: "f", ForgeRepoID: "1", RepoPath: "a/b", NamespaceID: "1", NamespacePath: "a", Name: "b", ProductionBranch: "main"}
	if _, err := s.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.ForgeRepoID = "2"
	_, err = s.CreateProject(ctx, p)
	if !IsUniqueViolation(err) {
		t.Fatalf("duplicate name: IsUniqueViolation(%v) = false", err)
	}
	if _, err := s.CreateIdentity(ctx, db.CreateIdentityParams{AccountID: 999, Forge: "x", ForgeUserID: "1", Username: "u"}); err == nil || IsUniqueViolation(err) {
		t.Fatalf("foreign key violation: IsUniqueViolation(%v) = true", err)
	}
}
