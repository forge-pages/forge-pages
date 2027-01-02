package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// accessViews returns the production and preview default access of a project.
func (a *API) accessViews(ctx context.Context, p db.Project) (prod, previews apitypes.EnvironmentAccess, rows []db.AccessPolicy, err error) {
	rows, err = a.Store.ListProjectAccessPolicies(ctx, p.ID)
	if err != nil {
		return prod, previews, nil, err
	}
	prod = a.Access.View(rows, access.Target{Kind: access.TargetProduction})
	previews = a.Access.View(rows, access.Target{Kind: access.TargetPreviews})
	return prod, previews, rows, nil
}

// repoPrivate tells whether a project's repository is not publicly readable: an anonymous lookup
// can't see it. Nil when the forge can't be asked.
func (a *API) repoPrivate(ctx context.Context, p db.Project) *bool {
	key := p.Forge + "\x00" + p.ForgeRepoID
	if v, ok := a.privacy().Get(key); ok {
		return &v
	}
	f, ok := a.Forges[p.Forge]
	if !ok {
		return nil
	}
	// The dashboard opens several views of a project at once, and each of them may ask.
	v, err, _ := a.privacyFlight.Do(key, func() (any, error) {
		_, err := f.RepoByID(context.WithoutCancel(ctx), "", p.ForgeRepoID)
		private := errors.Is(err, forge.ErrNotFound) || errors.Is(err, forge.ErrUnauthorized)
		if err != nil && !private {
			return nil, err
		}
		a.privacy().Set(key, private)
		return private, nil
	})
	if err != nil {
		return nil
	}
	private := v.(bool)
	return &private
}

// warnAccess adds the warning for a public environment backed by a private repository.
func warnAccess(v *apitypes.EnvironmentAccess, what string, p db.Project, private *bool) {
	if private != nil && *private && v.Effective == access.Public {
		v.Warnings = append(v.Warnings, fmt.Sprintf("%s public, but %s/%s is private", what, p.Forge, p.RepoPath))
	}
}

// accessViewer returns what shows one target's access with that warning. It asks the forge at most once, and
// only for a public target.
func (a *API) accessViewer(ctx context.Context, p db.Project, rows []db.AccessPolicy) func(access.Target) apitypes.EnvironmentAccess {
	private := sync.OnceValue(func() *bool { return a.repoPrivate(ctx, p) })
	return func(t access.Target) apitypes.EnvironmentAccess {
		view := a.Access.View(rows, t)
		if view.Effective == access.Public {
			warnAccess(&view, environmentIs(t), p, private())
		}
		return view
	}
}

// environmentIs starts a target's warning (warnAccess).
func environmentIs(t access.Target) string {
	switch t.Kind {
	case access.TargetProduction:
		return "production is"
	case access.TargetPreviews:
		return "previews are"
	default:
		return fmt.Sprintf("preview %d is", t.Preview)
	}
}

// GET /api/v1/projects/{p}/access
func (a *API) getAccess(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	prod, previews, rows, err := a.accessViews(r.ctx(), p)
	if err != nil {
		return nil, err
	}
	private := a.repoPrivate(r.ctx(), p)
	warnAccess(&prod, environmentIs(access.Target{Kind: access.TargetProduction}), p, private)
	warnAccess(&previews, environmentIs(access.Target{Kind: access.TargetPreviews}), p, private)
	out := apitypes.ProjectAccess{Project: p.Name, RepoPrivate: private, Production: prod, Previews: previews}
	for _, row := range rows {
		if row.Target == access.TargetPreview && (row.PendingUntil == nil || *row.PendingUntil > a.Now().Unix()) {
			out.OverrideCount++
		}
	}
	return out, nil
}

// putAccess applies an update to one target of a project the caller has the permission need on.
func (a *API) putAccess(r *request, need forge.Permission, target func() (access.Target, error)) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	p, err := a.project(r, need)
	if err != nil {
		return nil, err
	}
	t, err := target()
	if err != nil {
		return nil, err
	}
	var body apitypes.AccessUpdate
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	u, err := a.Access.Prepare(r.ctx(), body)
	if err != nil {
		return nil, err
	}
	var rows []db.AccessPolicy
	err = a.Store.Tx(r.ctx(), func(q *db.Queries) error {
		if err := a.Access.Apply(r.ctx(), q, p, t, u, accountRef(pr.Account)); err != nil {
			return err
		}
		rows, err = q.ListProjectAccessPolicies(r.ctx(), p.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return apitypes.AccessResult{Access: a.accessViewer(r.ctx(), p, rows)(t), GeneratedPassword: u.Generated}, nil
}

func accountRef(acc *db.Account) string { return fmt.Sprintf("account %d", acc.ID) }

func fixedTarget(kind string) func() (access.Target, error) {
	return func() (access.Target, error) { return access.Target{Kind: kind}, nil }
}

func (r *request) previewTarget() (access.Target, error) {
	n, err := r.previewPath("n")
	if err != nil {
		return access.Target{}, err
	}
	if err := access.ValidPreview(int64(n)); err != nil {
		return access.Target{}, err
	}
	return access.Target{Kind: access.TargetPreview, Preview: n}, nil
}

// PUT /api/v1/projects/{p}/access/production
func (a *API) putProductionAccess(r *request) (any, error) {
	return a.putAccess(r, forge.Admin, fixedTarget(access.TargetProduction))
}

// PUT /api/v1/projects/{p}/access/previews
func (a *API) putPreviewsAccess(r *request) (any, error) {
	return a.putAccess(r, forge.Admin, fixedTarget(access.TargetPreviews))
}

// PUT /api/v1/projects/{p}/previews/{n}/access
func (a *API) putPreviewAccess(r *request) (any, error) {
	return a.putAccess(r, forge.Write, r.previewTarget)
}

// GET /api/v1/projects/{p}/previews/{n}/access
func (a *API) getPreviewAccess(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	t, err := r.previewTarget()
	if err != nil {
		return nil, err
	}
	rows, err := a.Store.ListProjectAccessPolicies(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	return apitypes.PreviewAccess{Number: int64(t.Preview), EnvironmentAccess: a.accessViewer(r.ctx(), p, rows)(t)}, nil
}

// preparedAccess is the access part of a project write, hashed before its transaction.
type preparedAccess struct {
	production, previews *access.Update
}

func (a *API) prepareAccess(ctx context.Context, production, previews *apitypes.AccessUpdate) (preparedAccess, error) {
	var out preparedAccess
	for _, x := range []struct {
		in  *apitypes.AccessUpdate
		out **access.Update
	}{{production, &out.production}, {previews, &out.previews}} {
		if x.in == nil {
			continue
		}
		u, err := a.Access.Prepare(ctx, *x.in)
		if err != nil {
			return out, err
		}
		*x.out = &u
	}
	return out, nil
}

func (a *API) applyAccess(ctx context.Context, q *db.Queries, p db.Project, u preparedAccess, by string) error {
	if u.production != nil {
		if err := a.Access.Apply(ctx, q, p, access.Target{Kind: access.TargetProduction}, *u.production, by); err != nil {
			return err
		}
	}
	if u.previews != nil {
		if err := a.Access.Apply(ctx, q, p, access.Target{Kind: access.TargetPreviews}, *u.previews, by); err != nil {
			return err
		}
	}
	return nil
}

func (u preparedAccess) result(p apitypes.Project) apitypes.ProjectWriteResult {
	out := apitypes.ProjectWriteResult{Project: p}
	if u.production != nil {
		out.ProductionPassword = u.production.Generated
	}
	if u.previews != nil {
		out.PreviewPassword = u.previews.Generated
	}
	return out
}

// POST /api/v1/projects: register a project before its first upload.
func (a *API) createProject(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	var body apitypes.ProjectCreateRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	ref := strings.Trim(body.Repo, "/")
	if host, path, ok := strings.Cut(ref, "/"); !ok || host == "" || !strings.Contains(path, "/") {
		return nil, apierr.BadRequest("invalid_repo", "repo must be <forge host>/<owner>/<repo>, got %q", body.Repo)
	}
	if body.ProductionBranch != "" {
		if err := projects.ValidBranch(body.ProductionBranch); err != nil {
			return nil, err
		}
	}
	u, err := a.prepareAccess(r.ctx(), body.ProductionAccess, body.PreviewAccess)
	if err != nil {
		return nil, err
	}
	repo, err := a.Repos.Admin(r.ctx(), *pr.Account, ref, "registering a project", true)
	if err != nil {
		return nil, err
	}
	rr := projects.RepoRef{Forge: repo.Forge, RepoID: repo.ID, RepoPath: repo.Path, NamespaceID: repo.NamespaceID, NamespacePath: repo.NamespacePath}
	by := accountRef(pr.Account)
	p, err := a.Deploy.Register(r.ctx(), rr, strings.ToLower(body.Name), func(q *db.Queries, p db.Project) error {
		if body.ProductionBranch != "" {
			if _, err := projects.SetProductionBranch(r.ctx(), q, p, body.ProductionBranch, a.Now()); err != nil {
				return err
			}
		}
		return a.applyAccess(r.ctx(), q, p, u, by)
	})
	if err != nil {
		if e, ok := apierr.As(err); ok && e.Code == "name_taken" {
			return nil, apierr.Conflict("name_taken", "project name is unavailable").WithHint("Choose another name.")
		}
		return nil, err
	}
	a.Log.Info("project registered", "project", p.Name, "repo", p.Forge+"/"+p.RepoPath, "by", pr.Account.ID)
	v, err := a.fullProjectView(r, p, forge.Admin)
	if err != nil {
		return nil, err
	}
	r.status = http.StatusCreated
	return u.result(v), nil
}
