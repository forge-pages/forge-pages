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
	"github.com/forge-pages/forge-pages/server/internal/store"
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
	pr := r.principal
	if pr == nil {
		return nil, apierr.Unauthorized("unauthenticated", "you are not logged in").WithHint("Run: git pages login")
	}
	var p db.Project
	if pr.IsHuman() {
		if p, err = a.project(r, forge.Write); err != nil {
			return nil, err
		}
	} else {
		caller := deploy.Caller{CI: pr.CI, Token: pr.Token}
		repo := caller.Repo()
		p, err = a.Store.GetProjectByRepo(r.ctx(), db.GetProjectByRepoParams{Forge: repo.Forge, ForgeRepoID: repo.RepoID})
		if store.IsNotFound(err) {
			return map[string]any{"deleted": false}, nil
		}
		if err != nil {
			return nil, err
		}
		if ref := r.PathValue("p"); ref != "_" {
			named, err := projects.Resolve(r.ctx(), a.Store.Queries, ref)
			if err != nil || named.ID != p.ID {
				return nil, apierr.Forbidden("forbidden", "this token may only manage %s/%s", repo.Forge, repo.RepoPath)
			}
		}
		if ci := pr.CI; ci != nil {
			_, err := deploy.ResolveTarget(caller, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: int(n)})
			if err != nil {
				return nil, err
			}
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
	pr, err := r.human()
	if err != nil {
		return db.Project{}, err
	}
	p, err := projects.Resolve(r.ctx(), a.Store.Queries, r.PathValue("p"))
	if err != nil {
		return p, err
	}
	if err := a.Perms.Require(r.ctx(), *pr.Account, repoOf(p), need); err != nil {
		return p, err
	}
	return a.fresh(r, p), nil
}

// fresh re-reads a project after a permission lookup, which may have refreshed its repo path and
// namespace from the forge.
func (a *API) fresh(r *request, p db.Project) db.Project {
	if cur, err := a.Store.GetProject(r.ctx(), p.ID); err == nil {
		return cur
	}
	return p
}

func repoOf(p db.Project) perms.Repo {
	return perms.Repo{Forge: p.Forge, RepoID: p.ForgeRepoID, Path: p.RepoPath}
}
