package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/deploy"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func ciCaller(p *auth.Principal) (deploy.Caller, error) {
	switch {
	case p == nil:
		return deploy.Caller{}, apierr.Unauthorized("unauthenticated", "deploys need a CI identity token or a deploy token")
	case p.CI != nil:
		return deploy.Caller{CI: p.CI}, nil
	case p.Token != nil:
		return deploy.Caller{Token: p.Token}, nil
	}
	return deploy.Caller{}, apierr.Forbidden("ci_token_required", "deploys need a CI identity token or a deploy token, not a login session").
		WithHint("For manual deploys, create a deploy token: git pages token create <host>/<repo>")
}

// POST /api/v1/deployments: multipart with a "meta" JSON part followed by an "archive" part (tar.gz).
func (a *API) createDeployment(r *request) (any, error) {
	caller, err := ciCaller(r.principal)
	if err != nil {
		return nil, err
	}
	r.Body = http.MaxBytesReader(r.w, r.Body, int64(a.Cfg.Limits.MaxUploadSize)+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, apierr.BadRequest("invalid_request", "expected a multipart/form-data body: %v", err)
	}
	var meta apitypes.DeployRequest
	var gotMeta bool
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, apierr.BadRequest("invalid_request", "reading multipart body: %v", err)
		}
		switch part.FormName() {
		case "meta":
			dec := json.NewDecoder(io.LimitReader(part, 1<<20))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&meta); err != nil {
				return nil, apierr.BadRequest("invalid_meta", "invalid deploy metadata: %v", err)
			}
			gotMeta = true
		case "archive":
			if !gotMeta {
				return nil, apierr.BadRequest("invalid_request", "the meta part must come before the archive part")
			}
			res, err := a.Deploy.Deploy(r.ctx(), caller, meta, part)
			if err != nil {
				return nil, err
			}
			r.status = http.StatusCreated
			return res, nil
		default:
			_ = drain(part)
		}
	}
	return nil, apierr.BadRequest("invalid_request", "missing archive part")
}

func drain(p *multipart.Part) error { _, err := io.Copy(io.Discard, p); return err }

// DELETE /api/v1/projects/{p}/previews/{n}. {p} may be "_" for "the repo of this CI/deploy token".
func (a *API) deletePreview(r *request) (any, error) {
	n, err := r.intPath("n")
	if err != nil {
		return nil, err
	}
	var p db.Project
	if r.principal == nil || r.principal.IsHuman() {
		if p, err = a.project(r, forge.Write); err != nil {
			return nil, err
		}
	} else {
		caller, err := ciCaller(r.principal)
		if err != nil {
			return nil, err
		}
		var found bool
		if p, found, err = a.Deploy.AuthorizePreviewDelete(r.ctx(), caller, r.PathValue("p"), int(n)); err != nil {
			return nil, err
		}
		if !found {
			return map[string]any{"deleted": false}, nil
		}
	}
	deleted, err := a.Deploy.DeletePreview(r.ctx(), p, int(n))
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": deleted, "project": p.Name, "environment": projects.EnvironmentName(int(n))}, nil
}

// project resolves {p} for a human and requires a permission.
func (a *API) project(r *request, need forge.Permission) (db.Project, error) {
	p, _, err := a.projectWithPermission(r, need)
	return p, err
}

// projectWithPermission resolves {p} for a human, requires a permission and returns the
// caller's permission.
func (a *API) projectWithPermission(r *request, need forge.Permission) (db.Project, forge.Permission, error) {
	pr, err := r.human()
	if err != nil {
		return db.Project{}, forge.None, err
	}
	p, err := projects.Resolve(r.ctx(), a.Store.Queries, r.PathValue("p"))
	if err != nil {
		return p, forge.None, err
	}
	res, err := a.Perms.Require(r.ctx(), *pr.Account, repoOf(p), need)
	p = a.observed(r, p, res)
	return p, res.Permission, err
}

// observed records the repository a permission check saw on its project and returns the
// project as refreshed.
func (a *API) observed(r *request, p db.Project, res perms.Result) db.Project {
	if res.Observed == nil {
		return p
	}
	if cur, ok := a.Observer.Observe(r.ctx(), *res.Observed); ok && cur.ID == p.ID {
		return cur
	}
	return p
}

func repoOf(p db.Project) perms.Repo {
	return perms.Repo{Forge: p.Forge, RepoID: p.ForgeRepoID, Path: p.RepoPath}
}
