package deploy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/internal/apierr"
)

var firstRepo = repoKey{forge: "forge.example", id: "1"}

func TestLockOneRunsOneWaitsNewestWins(t *testing.T) {
	var l locks
	ctx := context.Background()
	release1, err := l.acquire(ctx, firstRepo)
	if err != nil {
		t.Fatal(err)
	}
	// Other projects are independent.
	releaseOther, err := l.acquire(ctx, repoKey{forge: "forge.example", id: "2"})
	if err != nil {
		t.Fatal(err)
	}
	releaseOther()

	type result struct {
		release func()
		err     error
	}
	second, third := make(chan result, 1), make(chan result, 1)
	go func() { r, err := l.acquire(ctx, firstRepo); second <- result{r, err} }()
	waitFor(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.m[firstRepo].waiting != nil })
	go func() { r, err := l.acquire(ctx, firstRepo); third <- result{r, err} }()

	r2 := <-second
	if e, ok := apierr.As(r2.err); !ok || e.Code != "superseded" || e.Status != 409 {
		t.Fatalf("older waiter: want 409 superseded, got %v", r2.err)
	}
	select {
	case <-third:
		t.Fatal("newest waiter ran while the lock was held")
	case <-time.After(20 * time.Millisecond):
	}
	release1()
	r3 := <-third
	if r3.err != nil {
		t.Fatal(r3.err)
	}
	r3.release()
	if _, held := l.m[firstRepo]; held {
		t.Fatal("lock not released")
	}
}

func TestLockWaiterCancelled(t *testing.T) {
	var l locks
	release, _ := l.acquire(context.Background(), firstRepo)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := l.acquire(ctx, firstRepo); done <- err }()
	waitFor(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.m[firstRepo].waiting != nil })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	release()
	if _, held := l.m[firstRepo]; held {
		t.Fatal("lock still held after the cancelled waiter")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for range 500 {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met")
}
