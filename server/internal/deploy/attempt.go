package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// defaultProvisionTimeout is how long a deploy waits for DNS records and certificates (spec 3.5).
const defaultProvisionTimeout = 5 * time.Minute

// TLS provides the DNS records and certificates a deployment needs before it is published. Labels
// are names of projects, or names reserved for them.
type TLS interface {
	// CheckProject fails when existing DNS records conflict with the names of a new label.
	CheckProject(ctx context.Context, label string) error
	// ProjectReady reports whether WaitProject would return at once. It makes no network requests.
	ProjectReady(ctx context.Context, label string, preview bool) bool
	// WaitProject provisions the hosts of a label's production or previews. It reports progress
	// only when it has to wait.
	WaitProject(ctx context.Context, label string, preview bool, progress func(stage, message string)) error
	// Changed tells that the required certificates may have changed. It doesn't block.
	Changed()
}

// attempt is one run of Deploy. It holds the repository's lock except while it waits for TLS.
type attempt struct {
	s        *Service
	caller   Caller
	req      apitypes.DeployRequest
	repo     projects.RepoRef
	preview  int // 0 for production
	env      string
	progress func(apitypes.DeployProgress) // nil if the client doesn't want it

	op      operation
	release func()          // set while the lock is held
	ctx     context.Context // ends when the request does or the deploy is superseded
	gen     *generation     // set once the upload passed validation

	stableID    string      // the registered project
	deadline    time.Time   // shared by provisioning and every requeue
	waited      atomic.Bool // progress was reported
	covered     map[coverage]bool
	reservation *db.NameReservation // the name a rename prepares
}

// coverage is a set of hosts that must be reachable over HTTPS before publishing.
type coverage struct {
	label   string
	preview bool
}

func (a *attempt) key() repoKey { return repoKey{a.repo.Forge, a.repo.RepoID} }

// lock queues for the repository. Afterwards the deploy is still the current one of its environment.
func (a *attempt) lock() error {
	ctx := a.ctx
	if !a.deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, a.deadline)
		defer cancel()
	}
	release, err := a.s.locks.acquire(ctx, a.key(), a.op)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && !a.deadline.IsZero() {
			return a.provisionError("waiting to activate", err)
		}
		return a.cause(err)
	}
	if !a.deadline.IsZero() && ctx.Err() != nil {
		release()
		return a.provisionError("waiting to activate", ctx.Err())
	}
	if a.gen != nil && !a.s.generations.current(a.gen) {
		release()
		return errSuperseded
	}
	a.release = release
	return nil
}

func (a *attempt) unlock() {
	if a.release != nil {
		a.release()
		a.release = nil
	}
}

// cause replaces the error of a cancelled operation with the reason it was cancelled for.
func (a *attempt) cause(err error) error {
	if a.ctx.Err() != nil {
		return context.Cause(a.ctx)
	}
	return err
}

// close ends the attempt: a rename that wasn't committed gives its reserved name back.
func (a *attempt) close() {
	if a.gen != nil {
		a.s.generations.finish(a.gen)
	}
	a.unlock()
	if a.reservation == nil {
		return
	}
	// The request may be over already. The token keeps this from touching a newer attempt's reservation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), 30*time.Second)
	defer cancel()
	err := a.s.Store.Tx(ctx, func(q *db.Queries) error {
		return store.ReleaseReservation(ctx, q, a.reservation.Token, a.s.Now().Unix())
	})
	if err != nil {
		a.s.Log.Error("releasing a reserved project name; the next start does it", "name", a.reservation.Name, "err", err)
		return
	}
	a.s.TLS.Changed()
}

// provision runs a step that talks to the DNS provider or the CA, without the lock and within the
// deploy's remaining provisioning time.
func (a *attempt) provision(what string, step func(ctx context.Context) error) error {
	a.unlock()
	if a.deadline.IsZero() {
		a.deadline = time.Now().Add(a.s.provisionTimeout())
	}
	ctx, cancel := context.WithDeadline(a.ctx, a.deadline)
	defer cancel()
	err := step(ctx)
	if err != nil {
		return a.provisionError(what, err)
	}
	return a.lock()
}

func (a *attempt) provisionError(what string, err error) error {
	if a.ctx.Err() != nil {
		return context.Cause(a.ctx)
	}
	if _, ok := apierr.As(err); ok {
		return err
	}
	const hint = "The server keeps trying, but never publishes this upload. Deploy again once it succeeds (git pages project show)."
	if errors.Is(err, context.DeadlineExceeded) {
		e := &apierr.Error{Status: http.StatusGatewayTimeout, Code: "tls_timeout", Message: fmt.Sprintf("%s took longer than %s; nothing was published", what, a.s.provisionTimeout())}
		return e.WithHint("%s", hint)
	}
	a.s.Log.Error("provisioning for a deploy", "what", what, "repo", a.repo.Forge+"/"+a.repo.RepoPath, "err", err)
	return apierr.BadGateway("tls_unavailable", "%s failed; nothing was published", what).WithHint("%s", hint)
}

func (a *attempt) report(stage, message string) {
	if a.ctx.Err() != nil {
		return
	}
	a.waited.Store(true)
	if a.progress != nil {
		a.progress(apitypes.DeployProgress{Stage: stage, Message: message})
	}
}

// uncheckedName rolls back the registration of a name that hasn't passed the DNS conflict check.
type uncheckedName string

func (u uncheckedName) Error() string {
	return fmt.Sprintf("the DNS records of %q are unchecked", string(u))
}

// register commits the project and what it needs, before any provisioning. A new project's name
// passes the DNS conflict check first; another name is checked if that one is taken meanwhile.
func (a *attempt) register() error {
	s := a.s
	initialName := ""
	if a.preview == 0 {
		initialName = a.req.Config.Name
	}
	checked := ""
	for {
		changed := false
		err := s.Store.Tx(a.ctx, func(q *db.Queries) error {
			changed = false
			p, created, err := projects.Ensure(a.ctx, q, a.repo, initialName, s.Now())
			if err != nil {
				return err
			}
			if created && s.TLS != nil {
				if p.Name != checked {
					return uncheckedName(p.Name)
				}
				if _, err := q.MarkProjectNamesChecked(a.ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: p.Name}); err != nil {
					return err
				}
			}
			if err := a.authorize(q, p); err != nil {
				return err
			}
			if a.preview > 0 && p.PreviewWildcard == 0 {
				if p, err = q.RequirePreviewWildcard(a.ctx, p.StableID); err != nil {
					return err
				}
				changed = true
			}
			a.stableID = p.StableID
			return nil
		})
		var name uncheckedName
		if errors.As(err, &name) {
			checked = string(name)
			if err := a.provision("checking the DNS records of "+checked, func(ctx context.Context) error { return s.TLS.CheckProject(ctx, checked) }); err != nil {
				return err
			}
			if err := a.namespaceEnabled(a.repo.NamespaceID, a.repo.NamespacePath); err != nil {
				return err
			}
			continue
		}
		if err == nil && changed && s.TLS != nil {
			s.TLS.Changed()
		}
		return a.cause(err)
	}
}

// authorize repeats the checks that can change while a deploy waits, see also Deploy. CI and
// project tokens may expire meanwhile, but not be revoked.
func (a *attempt) authorize(q *db.Queries, p db.Project) error {
	if a.preview == 0 && a.caller.CI != nil {
		if err := checkProductionBranch(a.caller.CI, p); err != nil {
			return err
		}
	}
	if t := a.caller.Token; t != nil {
		cur, err := q.GetDeployToken(a.ctx, t.ID)
		if store.IsNotFound(err) || err == nil && cur.TokenHash != t.TokenHash {
			return apierr.Unauthorized("invalid_token", "the project token was revoked while the deploy was waiting")
		}
		return err
	}
	return nil
}

func (a *attempt) namespaceEnabled(id, path string) error {
	ok, err := a.s.Namespaces.Allowed(a.ctx, a.repo.Forge, id, path)
	if err != nil {
		return a.cause(err)
	}
	if !ok {
		return namespaceNotEnabled(a.repo.Forge, path)
	}
	return nil
}

// prepare waits until the project's current names, or the one it is renamed to, are covered. It
// returns under the lock with the project to publish to.
func (a *attempt) prepare() (db.Project, error) {
	s := a.s
	for {
		p, err := s.Store.GetProjectByStableID(a.ctx, a.stableID)
		if store.IsNotFound(err) {
			return p, errSuperseded
		}
		if err != nil || s.TLS == nil {
			return p, a.cause(err)
		}
		need := coverage{label: p.Name, preview: a.preview > 0}
		if name := a.newName(p); name != "" {
			if a.reservation == nil {
				if err := a.reserve(p, name); err != nil {
					return p, err
				}
				continue // the project may have changed while the name was checked
			}
			// Previews move to the new name too. Their wildcard can become required during the wait.
			need = coverage{label: name}
			if a.covered[need] && p.PreviewWildcard == 1 {
				need.preview = true
			}
		}
		if a.covered[need] {
			return p, nil
		}
		if !s.TLS.ProjectReady(a.ctx, need.label, need.preview) {
			err := a.provision(a.describe(need), func(ctx context.Context) error {
				return s.TLS.WaitProject(ctx, need.label, need.preview, a.report)
			})
			if err != nil {
				if !a.renamedSince(p) {
					return p, err
				}
				if err := a.lock(); err != nil {
					return p, err
				}
				continue
			}
		}
		a.covered[need] = true
	}
}

// renamedSince reports whether another environment's deploy renamed the project since p was read.
// A wait for the old name fails then, and the new name is covered already.
func (a *attempt) renamedSince(p db.Project) bool {
	cur, err := a.s.Store.GetProjectByStableID(a.ctx, p.StableID)
	return err == nil && cur.Name != p.Name
}

func (a *attempt) describe(c coverage) string {
	if c.preview {
		return fmt.Sprintf("preparing the previews of %s (*.%s.%s)", c.label, c.label, a.s.Cfg.BaseDomain)
	}
	return fmt.Sprintf("preparing the certificate for *.%s", a.s.Cfg.BaseDomain)
}

// newName is the name a production deploy changes the project's name to, or "".
func (a *attempt) newName(p db.Project) string {
	if name := a.req.Config.Name; a.preview == 0 && name != p.Name {
		return name
	}
	return ""
}

// reserve holds the new name of a rename and runs its DNS conflict check. The project keeps its
// current name and keeps serving under it until publish.
func (a *attempt) reserve(p db.Project, name string) error {
	s := a.s
	var r db.NameReservation
	err := s.Store.Tx(a.ctx, func(q *db.Queries) error {
		var err error
		r, err = projects.Reserve(a.ctx, q, p, name, s.Now())
		return err
	})
	if err != nil {
		return a.cause(err)
	}
	a.reservation = &r
	err = a.provision("checking the DNS records of "+name, func(ctx context.Context) error { return s.TLS.CheckProject(ctx, name) })
	if err != nil {
		return err
	}
	n, err := s.Store.MarkReservationChecked(a.ctx, r.Token)
	if err == nil && n == 0 {
		return errSuperseded
	}
	if err != nil {
		return a.cause(err)
	}
	s.TLS.Changed()
	return nil
}

// publish commits the deployment, the active pointer and a rename together. It runs under the
// lock, directly after prepare.
func (a *attempt) publish(p db.Project, upload *sitestore.Upload, stats Stats) (db.Project, db.Deployment, bool, error) {
	s := a.s
	var d db.Deployment
	// The repository may have moved to another namespace during the wait.
	if err := a.namespaceEnabled(p.NamespaceID, p.NamespacePath); err != nil {
		return p, d, false, err
	}
	if !s.generations.current(a.gen) {
		return p, d, false, errSuperseded
	}
	if a.waited.Load() {
		a.report(apitypes.DeployStageActivating, "publishing the site")
	}
	id, err := s.reserveDeployment(a.ctx)
	if err != nil {
		return p, d, false, a.cause(err)
	}
	cfgJSON, err := json.Marshal(a.req.Config)
	if err != nil {
		return p, d, false, err
	}
	var prn *int64
	if a.preview > 0 {
		prn = store.Ptr(int64(a.preview))
	}
	ref, sha := a.req.Ref, a.req.CommitSHA
	if ci := a.caller.CI; ci != nil {
		ref = ci.Ref
		if sha == "" {
			sha = ci.SHA
		}
	}
	now := s.Now()
	renamed := false
	err = s.Store.Tx(a.ctx, func(q *db.Queries) error {
		p, err = q.GetProjectByStableID(a.ctx, a.stableID)
		if store.IsNotFound(err) {
			return errSuperseded
		}
		if err != nil {
			return err
		}
		if err := a.authorize(q, p); err != nil {
			return err
		}
		if name := a.newName(p); name != "" {
			if a.reservation != nil {
				p, err = store.CommitRename(a.ctx, q, a.reservation.Token, now.Unix())
				if store.IsNotFound(err) {
					return errSuperseded
				}
			} else {
				p, err = projects.Rename(a.ctx, q, p, name, now)
			}
			if err != nil {
				return err
			}
			renamed = true
		}
		d, err = q.CreateDeployment(a.ctx, db.CreateDeploymentParams{
			ID: id, ProjectID: p.ID, Environment: a.env, PreviewNumber: prn,
			CommitSha: sha, Ref: ref, Config: string(cfgJSON), FileCount: int64(stats.Files),
			SizeBytes: stats.Bytes, CreatedBy: a.caller.Describe(), CreatedAt: now.Unix(),
		})
		if err != nil {
			return err
		}
		if err := s.activate(a.ctx, q, p, d, a.preview); err != nil {
			return err
		}
		// If the commit fails after the move, GC can remove the directory once it
		// confirms that the deployment row is absent.
		return upload.Publish(id)
	})
	if err != nil {
		return p, d, false, a.cause(err)
	}
	if renamed && a.reservation != nil {
		a.reservation = nil
		s.TLS.Changed()
	}
	return p, d, renamed, nil
}
