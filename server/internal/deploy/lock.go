package deploy

import (
	"context"
	"slices"
	"sync"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

// locks serialises the operations on a repository: one runs, the others queue in order. At most
// one deploy per environment waits, and a newer one replaces it (spec 3.5, 3.7).
type locks struct {
	mu  sync.Mutex
	seq uint64
	m   map[repoKey]*lockState
}

// repoKey also identifies repositories that do not have a project yet.
type repoKey struct {
	forge string
	id    string
}

// lockState exists while an operation runs.
type lockState struct {
	waiting []*waiter
}

type waiter struct {
	operation
	ready chan error // buffered: nil hands the lock over
}

// operation is a place in a repository's queue. The zero value never replaces another operation
// and is never replaced (deletions, rollbacks).
type operation struct {
	env string // environment a deploy writes, else ""
	seq uint64 // arrival order of deploys
}

var errSuperseded = apierr.Conflict("superseded", "a newer deploy, a rollback or a deletion for this environment arrived while this deploy was waiting; nothing was published")

// newDeploy returns the operation of a deploy that arrives now. It keeps its age when the deploy
// releases the lock and queues again.
func (l *locks) newDeploy(env string) operation {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	return operation{env: env, seq: l.seq}
}

// acquire blocks until the operation may run, and returns a release func. A deploy fails with
// errSuperseded when a newer one for the same environment waits too.
func (l *locks) acquire(ctx context.Context, id repoKey, op operation) (func(), error) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[repoKey]*lockState{}
	}
	st, running := l.m[id]
	if !running {
		l.m[id] = &lockState{}
		l.mu.Unlock()
		return func() { l.release(id) }, nil
	}
	if op.env != "" {
		if i := slices.IndexFunc(st.waiting, func(w *waiter) bool { return w.env == op.env }); i >= 0 {
			old := st.waiting[i]
			if old.seq > op.seq { // op released the lock earlier and comes back
				l.mu.Unlock()
				return nil, errSuperseded
			}
			old.ready <- errSuperseded
			st.waiting = slices.Delete(st.waiting, i, i+1)
		}
	}
	w := &waiter{operation: op, ready: make(chan error, 1)}
	st.waiting = append(st.waiting, w)
	l.mu.Unlock()

	select {
	case err := <-w.ready:
		if err != nil {
			return nil, err
		}
		return func() { l.release(id) }, nil
	case <-ctx.Done():
		l.mu.Lock()
		if i := slices.Index(st.waiting, w); i >= 0 {
			st.waiting = slices.Delete(st.waiting, i, i+1)
			l.mu.Unlock()
			return nil, ctx.Err()
		}
		l.mu.Unlock()
		// We were handed the lock (or superseded) concurrently.
		if err := <-w.ready; err == nil {
			l.release(id)
		}
		return nil, ctx.Err()
	}
}

func (l *locks) release(id repoKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.m[id]
	if st == nil {
		return
	}
	if len(st.waiting) > 0 {
		w := st.waiting[0]
		st.waiting = slices.Delete(st.waiting, 0, 1)
		w.ready <- nil // hand over; the repository stays locked
		return
	}
	delete(l.m, id)
}

// generations tracks, for every repository environment, the one validated deploy that may still
// publish to it (spec 3.5). Deploys start and are invalidated under the repository's lock, so one
// that is current under that lock stays current until it is released. The state is only
// in memory: no deploy survives a restart.
type generations struct {
	mu   sync.Mutex
	last uint64 // never reset, so a recreated project can't match an earlier generation
	m    map[repoKey]map[string]*generation
}

type generation struct {
	repo   repoKey
	env    string
	number uint64
	cancel context.CancelCauseFunc
}

// start makes a deploy that passed validation the current one of its environment. The returned
// context ends with errSuperseded as its cause once that is no longer true.
func (g *generations) start(ctx context.Context, repo repoKey, env string) (context.Context, *generation) {
	ctx, cancel := context.WithCancelCause(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.drop(repo, env)
	if g.m == nil {
		g.m = map[repoKey]map[string]*generation{}
	}
	if g.m[repo] == nil {
		g.m[repo] = map[string]*generation{}
	}
	g.last++
	gen := &generation{repo: repo, env: env, number: g.last, cancel: cancel}
	g.m[repo][env] = gen
	return ctx, gen
}

func (g *generations) current(gen *generation) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cur := g.m[gen.repo][gen.env]
	return cur != nil && cur.number == gen.number
}

// finish forgets a deploy that is done, whether it published or not.
func (g *generations) finish(gen *generation) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if cur := g.m[gen.repo][gen.env]; cur != nil && cur.number == gen.number {
		g.drop(gen.repo, gen.env)
	}
	gen.cancel(nil)
}

// invalidate supersedes the deploy to one environment that is still waiting to publish, if any.
func (g *generations) invalidate(repo repoKey, env string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.drop(repo, env)
}

// invalidateAll supersedes every deploy of the repository that is still waiting to publish.
func (g *generations) invalidateAll(repo repoKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for env := range g.m[repo] {
		g.drop(repo, env)
	}
}

func (g *generations) drop(repo repoKey, env string) {
	gen := g.m[repo][env]
	if gen == nil {
		return
	}
	gen.cancel(errSuperseded)
	delete(g.m[repo], env)
	if len(g.m[repo]) == 0 {
		delete(g.m, repo)
	}
}
