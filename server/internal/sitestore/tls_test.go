package sitestore

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestLockTLS(t *testing.T) {
	ctx := context.Background()
	s := New(t.TempDir())
	short := func() context.Context {
		c, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		t.Cleanup(cancel)
		return c
	}
	first, err := s.LockTLS(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.LockTLS(short(), false)
	if err != nil {
		t.Fatalf("two writers can't share the lock: %v", err)
	}
	if _, err := s.LockTLS(short(), true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive lock while writers hold it: %v", err)
	}
	first()
	second()
	exclusive, err := s.LockTLS(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(s.Root()).LockTLS(short(), false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("writer got the lock during a backup: %v", err)
	}
	exclusive()
	again, err := s.LockTLS(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	again()
	if fi, err := os.Stat(s.TLSLockPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock file: %v, %v", fi, err)
	}
}
