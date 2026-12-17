package deploy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

var firstRepo = repoKey{forge: "forge.example", id: "1"}

func TestLockOneRunsOneWaitsNewestWins(t *testing.T) {
	var l locks
	ctx := context.Background()
	release1, err := l.acquire(ctx, firstRepo, deployOp(&l, "production"))
	if err != nil {
		t.Fatal(err)
	}
	// Other projects are independent.
	releaseOther, err := l.acquire(ctx, repoKey{forge: "forge.example", id: "2"}, operation{})
	if err != nil {
		t.Fatal(err)
	}
	releaseOther()

	type result struct {
		release func()
		err     error
	}
	second, third := make(chan result, 1), make(chan result, 1)
	go func() { r, err := l.acquire(ctx, firstRepo, deployOp(&l, "production")); second <- result{r, err} }()
	waitFor(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.m[firstRepo].waiting) > 0 })
	go func() { r, err := l.acquire(ctx, firstRepo, deployOp(&l, "production")); third <- result{r, err} }()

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
	release, _ := l.acquire(context.Background(), firstRepo, operation{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := l.acquire(ctx, firstRepo, deployOp(&l, "production")); done <- err }()
	waitFor(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.m[firstRepo].waiting) > 0 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	release()
	if _, held := l.m[firstRepo]; held {
		t.Fatal("lock still held after the cancelled waiter")
	}
}

func deployOp(l *locks, env string) operation { return l.newDeploy(env) }

// Only deploys for the same environment replace each other. Everything else keeps its place, and a
// deploy that comes back after a TLS wait doesn't replace a newer one.
func TestLockQueue(t *testing.T) {
	var l locks
	ctx := context.Background()
	returning := l.newDeploy("pr-1")
	release, err := l.acquire(ctx, firstRepo, operation{})
	if err != nil {
		t.Fatal(err)
	}
	queued := func() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.m[firstRepo].waiting) }
	order := make(chan string, 10)
	enqueue := func(name string, op operation, want int) {
		t.Helper()
		go func() {
			done, err := l.acquire(ctx, firstRepo, op)
			if err != nil {
				order <- name + " superseded"
				return
			}
			order <- name
			done()
		}()
		waitFor(t, func() bool { return queued() == want })
	}
	enqueue("production", l.newDeploy("production"), 1)
	enqueue("old preview", l.newDeploy("pr-1"), 2)
	enqueue("delete", operation{}, 3)
	enqueue("rollback", operation{}, 4)
	enqueue("new preview", l.newDeploy("pr-1"), 4)
	if got := <-order; got != "old preview superseded" {
		t.Fatalf("got %q", got)
	}
	if _, err := l.acquire(ctx, firstRepo, returning); !errors.Is(err, errSuperseded) {
		t.Fatalf("a returning older deploy: %v", err)
	}
	release()
	for _, want := range []string{"production", "delete", "rollback", "new preview"} {
		if got := <-order; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestGenerations(t *testing.T) {
	var g generations
	ctx := context.Background()
	stale := func(ctx context.Context, gen *generation) {
		t.Helper()
		if g.current(gen) || !errors.Is(context.Cause(ctx), errSuperseded) {
			t.Fatalf("still current: %v", context.Cause(ctx))
		}
	}
	ctxA, a := g.start(ctx, firstRepo, "production")
	ctxP, p := g.start(ctx, firstRepo, "pr-1")
	ctxB, b := g.start(ctx, firstRepo, "production")
	stale(ctxA, a)
	if !g.current(b) || !g.current(p) || ctxP.Err() != nil || ctxB.Err() != nil {
		t.Fatal("a deploy superseded another environment or itself")
	}
	g.finish(a) // must not end the newer one
	if !g.current(b) {
		t.Fatal("a stale deploy ended its successor")
	}
	g.invalidate(firstRepo, "pr-1")
	stale(ctxP, p)
	g.invalidateAll(firstRepo)
	stale(ctxB, b)
	_, c := g.start(ctx, firstRepo, "production")
	if c.number <= b.number || g.current(b) {
		t.Fatal("generations must stay unique after a deletion")
	}
	g.finish(c)
	if len(g.m) != 0 {
		t.Fatalf("left over: %v", g.m)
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
