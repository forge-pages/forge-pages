package sitestore

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestUploadLifecycle(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if free, err := s.Free(1); !free || err != nil {
		t.Fatalf("Free(1) = %v, %v", free, err)
	}
	u, err := s.Stage()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(u.Dir, "index.html"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepStaging(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(u.Dir); err != nil {
		t.Fatal("the sweep removed an upload in progress")
	}
	if err := u.Publish(1); err != nil {
		t.Fatal(err)
	}
	u.Close()
	if b, err := os.ReadFile(filepath.Join(s.Dir(1), "index.html")); err != nil || string(b) != "hi" {
		t.Fatalf("published file: %q, %v", b, err)
	}
	if free, _ := s.Free(1); free {
		t.Fatal("published ID is still free")
	}
	if ids, err := s.DeploymentIDs(); err != nil || !slices.Equal(ids, []int64{1}) {
		t.Fatalf("DeploymentIDs = %v, %v", ids, err)
	}
	if err := s.Remove(1, 2); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.DeploymentIDs(); len(ids) != 0 {
		t.Fatalf("Remove left %v", ids)
	}
}

func TestSweepStagingRemovesOldUploads(t *testing.T) {
	s := New(t.TempDir())
	u, err := s.Stage()
	if err != nil {
		t.Fatal(err)
	}
	dir := u.Dir
	u.Close() // unlocks; simulate a crashed upload by recreating its directory
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepStaging(time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("the sweep removed a recent directory")
	}
	if err := s.SweepStaging(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the sweep kept an old directory: %v", err)
	}
}
