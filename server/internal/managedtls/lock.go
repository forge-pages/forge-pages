package managedtls

import (
	"context"
	"sync"
)

// keyedLock serialises work per key. Waiting ends with the context.
type keyedLock struct {
	mu sync.Mutex
	m  map[string]*keyLock
}

type keyLock struct {
	held chan struct{} // holds one element while locked
	refs int           // holder and waiters
}

func (l *keyedLock) ref(key string) *keyLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]*keyLock{}
	}
	k := l.m[key]
	if k == nil {
		k = &keyLock{held: make(chan struct{}, 1)}
		l.m[key] = k
	}
	k.refs++
	return k
}

func (l *keyedLock) unref(key string, k *keyLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k.refs--; k.refs == 0 {
		delete(l.m, key)
	}
}

// lock waits for key and returns its unlock function.
func (l *keyedLock) lock(ctx context.Context, key string) (unlock func(), err error) {
	k := l.ref(key)
	select {
	case k.held <- struct{}{}:
		return func() { <-k.held; l.unref(key, k) }, nil
	case <-ctx.Done():
		l.unref(key, k)
		return nil, ctx.Err()
	}
}

// tryLock locks key only if nobody holds it.
func (l *keyedLock) tryLock(key string) (unlock func(), ok bool) {
	k := l.ref(key)
	select {
	case k.held <- struct{}{}:
		return func() { <-k.held; l.unref(key, k) }, true
	default:
		l.unref(key, k)
		return nil, false
	}
}
