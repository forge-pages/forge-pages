package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/server"
)

func TestBackup(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "backed up"})
	dir := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(context.Background(), e.cfg, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "forge-pages.db")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "deployments", fmt.Sprint(res.DeploymentID), "index.html"))
	if err != nil || string(b) != "backed up" {
		t.Fatalf("deployment files: %q %v", b, err)
	}
	if err := server.Backup(context.Background(), e.cfg, dir); err == nil {
		t.Fatal("backup overwrote an existing snapshot")
	}
}

func TestBackupFailsIfPublishedFilesAreMissing(t *testing.T) {
	e := newEnv(t, "")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "backed up"})
	src := filepath.Join(e.cfg.DataDir, "deployments", fmt.Sprint(res.DeploymentID))
	if err := os.Rename(src, src+".hold"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(context.Background(), e.cfg, dir); err == nil {
		t.Fatal("backup succeeded with missing files")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed backup left files in the destination: %v, %v", entries, err)
	}
	if err := os.Rename(src+".hold", src); err != nil {
		t.Fatal(err)
	}
	if err := server.Backup(context.Background(), e.cfg, dir); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestRestore(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	v1 := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "v1"})
	snap := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(ctx, e.cfg, snap); err != nil {
		t.Fatal(err)
	}
	info, err := server.CheckSnapshot(ctx, snap)
	if err != nil || info.Deployments != 1 || info.SchemaVersion < 1 {
		t.Fatalf("check: %+v, %v", info, err)
	}
	before := listTree(t, snap)

	// A stopped server's data dir with state the restore must replace.
	cfg := *e.cfg
	cfg.DataDir = t.TempDir()
	old, err := server.New(ctx, &cfg, e.srv.Log, server.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	for _, p := range []string{"deployments/999/index.html", "staging/upload-1/x", "forge-pages.db-wal", "forge-pages.db-shm"} {
		writeFile(t, filepath.Join(cfg.DataDir, p), "stale")
	}

	if _, err := server.Restore(ctx, &cfg, snap); err != nil {
		t.Fatal(err)
	}
	if got := listTree(t, snap); !slices.Equal(got, before) {
		t.Fatalf("restore changed the snapshot:\n%v\n%v", before, got)
	}
	for _, p := range []string{"deployments/999", "staging/upload-1", "forge-pages.db-wal", "forge-pages.db-shm"} {
		if _, err := os.Stat(filepath.Join(cfg.DataDir, p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived the restore: %v", p, err)
		}
	}
	restored, err := server.New(ctx, &cfg, e.srv.Log, server.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = docs
	w := httptest.NewRecorder()
	restored.Public.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != "v1" {
		t.Fatalf("restored site: %d %q", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "deployments", fmt.Sprint(v1.DeploymentID), "index.html")); err != nil {
		t.Fatal(err)
	}
	// The recorded CI run comes back with the database.
	r = httptest.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/projects/docs/deployments/%d", e.cfg.PublicURL, v1.DeploymentID), nil)
	r.Header.Set("Authorization", "Bearer "+alice)
	w = httptest.NewRecorder()
	restored.Public.ServeHTTP(w, r)
	var d apitypes.Deployment
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.CI == nil || d.CI.Actor != "alice" || d.Links.Run == "" {
		t.Fatalf("restored deployment: %d %s %v", w.Code, w.Body.String(), err)
	}
}

func TestCheckSnapshotRejectsBrokenSnapshots(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	good := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(ctx, e.cfg, good); err != nil {
		t.Fatal(err)
	}
	for name, breakIt := range map[string]func(dir string){
		"no database":        func(dir string) { _ = os.Remove(filepath.Join(dir, "forge-pages.db")) },
		"no deployments dir": func(dir string) { _ = os.RemoveAll(filepath.Join(dir, "deployments")) },
		"missing deployment": func(dir string) { _ = os.RemoveAll(filepath.Join(dir, "deployments", fmt.Sprint(res.DeploymentID))) },
		"not sqlite":         func(dir string) { writeFile(t, filepath.Join(dir, "forge-pages.db"), "not a database") },
		"newer schema": func(dir string) {
			sqldb, err := sql.Open("sqlite", filepath.Join(dir, "forge-pages.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer sqldb.Close()
			if _, err := sqldb.Exec(`INSERT INTO schema_migrations (version, name) VALUES (9999, '9999_future.sql')`); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "snap")
			if err := copyDir(good, dir); err != nil {
				t.Fatal(err)
			}
			breakIt(dir)
			before := listTree(t, dir)
			if _, err := server.CheckSnapshot(ctx, dir); err == nil {
				t.Fatal("broken snapshot accepted")
			}
			if got := listTree(t, dir); !slices.Equal(got, before) {
				t.Fatalf("check wrote to the snapshot:\n%v\n%v", before, got)
			}
			cfg := *e.cfg
			cfg.DataDir = t.TempDir()
			if _, err := server.Restore(ctx, &cfg, dir); err == nil {
				t.Fatal("restore accepted a broken snapshot")
			}
			if entries, _ := os.ReadDir(cfg.DataDir); len(entries) != 0 {
				t.Fatalf("failed restore wrote to the data dir: %v", entries)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// listTree lists the paths and sizes under dir.
func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, fmt.Sprintf("%s %d %s", rel, info.Size(), info.ModTime()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o750)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o600)
	})
}
