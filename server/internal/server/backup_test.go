package server_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
