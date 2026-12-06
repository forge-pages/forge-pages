package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/forge-pages/forge-pages/internal/store/db"
)

func TestOpenExistingGitPagesDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy, err := OpenFile(ctx, filepath.Join(dir, "git-pages.db"))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := legacy.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.GetAccount(ctx, acc.ID)
	if err != nil || got.Name != acc.Name {
		t.Fatalf("existing account: %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected new database: %v", err)
	}
}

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
