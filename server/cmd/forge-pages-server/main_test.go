package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store"
)

// emptySnapshot creates a valid snapshot of a server without deployments.
func emptySnapshot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "deployments"), 0o750); err != nil {
		t.Fatal(err)
	}
	return dir
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root := newRoot(&stdout, &stderr)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), err
}

func TestRestoreCheck(t *testing.T) {
	snap := emptySnapshot(t)
	out, err := run(t, "restore", "--check", snap)
	if err != nil || !strings.HasPrefix(out, "Snapshot "+snap+" is valid: ") || strings.Count(out, "\n") != 1 || !strings.Contains(out, "0 deployments") {
		t.Fatalf("restore --check: %q, %v", out, err)
	}
	if err := os.RemoveAll(filepath.Join(snap, "deployments")); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "restore", "--check", snap); err == nil {
		t.Fatalf("invalid snapshot passed: %q", out)
	}
}

func TestRestore(t *testing.T) {
	snap := emptySnapshot(t)
	dataDir := t.TempDir()
	cfg := filepath.Join(t.TempDir(), "server.yml")
	yml := "public_url: https://pages.example.com\nbase_domain: pages.example.com\ndata_dir: " + dataDir + "\n"
	if err := os.WriteFile(cfg, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "--config", cfg, "restore", snap)
	if err != nil || !strings.Contains(out, " into "+dataDir+": ") {
		t.Fatalf("restore: %q, %v", out, err)
	}
	for _, p := range []string{store.FileName, "deployments", "staging"} {
		if _, err := os.Stat(filepath.Join(dataDir, p)); err != nil {
			t.Error(err)
		}
	}
}
