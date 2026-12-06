package deploy

import (
	"context"
	"sync"

	"github.com/git-pages/git-pages/internal/apierr"
)

// locks serialises deploys per project: one runs, at most one waits, and a newer waiter
// supersedes an older one (spec 3.7).
type locks struct {
	mu sync.Mutex
	m  map[int64]*lockState
}

type lockState struct {
	waiting chan error
}

var errSuperseded = apierr.Conflict("superseded", "a newer deploy for this project arrived while this one was waiting")

// acquire blocks until the caller may deploy the project, and returns a release func.
func (l *locks) acquire(ctx context.Context, id int64) (func(), error) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[int64]*lockState{}
	}
	st, running := l.m[id]
	if !running {
		l.m[id] = &lockState{}
		l.mu.Unlock()
		return func() { l.release(id) }, nil
	}
	if st.waiting != nil {
		st.waiting <- errSuperseded
	}
	ch := make(chan error, 1)
	st.waiting = ch
	l.mu.Unlock()

	select {
	case err := <-ch:
		if err != nil {
			return nil, err
		}
		return func() { l.release(id) }, nil
	case <-ctx.Done():
		l.mu.Lock()
		if st.waiting == ch {
			st.waiting = nil
			l.mu.Unlock()
			return nil, ctx.Err()
		}
		l.mu.Unlock()
		// We were handed the lock (or superseded) concurrently.
		if err := <-ch; err == nil {
			l.release(id)
		}
		return nil, ctx.Err()
	}
}

func (l *locks) release(id int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.m[id]
	if st == nil {
		return
	}
	if st.waiting != nil {
		ch := st.waiting
		st.waiting = nil
		ch <- nil // hand over; the project stays locked
		return
	}
	delete(l.m, id)
}
