package api

import (
	"errors"
	"strings"
	"time"

	"github.com/git-pages/git-pages/internal/apierr"
	"github.com/git-pages/git-pages/internal/auth"
	"github.com/git-pages/git-pages/internal/config"
	"github.com/git-pages/git-pages/internal/forge"
	"github.com/git-pages/git-pages/internal/perms"
	"github.com/git-pages/git-pages/internal/projects"
	"github.com/git-pages/git-pages/internal/secretbox"
	"github.com/git-pages/git-pages/internal/store"
	"github.com/git-pages/git-pages/internal/store/db"
)

type projectView struct {
	Name             string      `json:"name"`
	Forge            string      `json:"forge"`
	Repo             string      `json:"repo"`
	RepoID           string      `json:"repo_id"`
	ProductionBranch string      `json:"production_branch"`
	URL              string      `json:"url"`
	ActiveDeployment *int64      `json:"active_deployment,omitempty"`
	Previews         int         `json:"previews"`
	Domain           *domainView `json:"domain,omitempty"`
	Permission       string      `json:"permission,omitempty"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

type domainView struct {
	Domain       string     `json:"domain"`
	Verified     bool       `json:"verified"`
	LastError    string     `json:"last_error,omitempty"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	CNAMETarget  string     `json:"cname_target"`
	TXTRecord    string     `json:"txt_record"`
	TXTValue     string     `json:"txt_value"`
}

func ts(v int64) time.Time { return time.Unix(v, 0).UTC() }

func tsp(v *int64) *time.Time {
	if v == nil {
		return nil
	}
	t := ts(*v)
	return &t
}

func (a *API) projectView(r *request, p db.Project, perm string) projectView {
	v := projectView{
		Name: p.Name, Forge: p.Forge, Repo: p.RepoPath, RepoID: p.ForgeRepoID, ProductionBranch: p.ProductionBranch,
		URL: a.Deploy.EnvironmentURL(p.Name, 0), ActiveDeployment: p.ActiveDeploymentID, Permission: perm,
		CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
	}
	if pvs, err := a.Store.ListPreviews(r.ctx(), p.ID); err == nil {
		v.Previews = len(pvs)
	}
	if d, err := a.Store.GetProjectDomain(r.ctx(), p.ID); err == nil {
		st := a.Domains.StatusOf(p, d)
		v.Domain = &domainView{
			Domain: st.Domain, Verified: st.Verified, LastError: st.LastError, FailingSince: tsp(st.FailingSince),
			CNAMETarget: st.CNAMETarget, TXTRecord: st.TXTRecord, TXTValue: st.TXTValue,
		}
	}
	return v
}

// GET /api/v1/projects: projects the caller can read.
func (a *API) listProjects(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	ps, err := a.Store.ListProjects(r.ctx())
	if err != nil {
		return nil, err
	}
	out := []projectView{}
	var lastErr error
	for _, p := range ps {
		perm, err := a.Perms.Of(r.ctx(), *pr.Account, repoOf(p))
		if err != nil {
			lastErr = err
			continue
		}
		if perm >= forge.Read {
			out = append(out, a.projectView(r, p, perm.String()))
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

// GET /api/v1/projects/{p}
func (a *API) getProject(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	perm, _ := a.Perms.Of(r.ctx(), *r.principal.Account, repoOf(p))
	return a.projectView(r, p, perm.String()), nil
}

// PATCH /api/v1/projects/{p} {"production_branch": "..."}
func (a *API) patchProject(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	var body struct {
		ProductionBranch *string `json:"production_branch"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	if body.ProductionBranch != nil {
		b := strings.TrimPrefix(*body.ProductionBranch, "refs/heads/")
		if err := projects.ValidBranch(b); err != nil {
			return nil, err
		}
		if err := a.Store.SetProductionBranch(r.ctx(), db.SetProductionBranchParams{ProductionBranch: b, UpdatedAt: a.now().Unix(), ID: p.ID}); err != nil {
			return nil, err
		}
		p.ProductionBranch = b
	}
	return a.projectView(r, p, forge.Admin.String()), nil
}

// DELETE /api/v1/projects/{p}
func (a *API) deleteProject(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	return nil, a.Deploy.DeleteProject(r.ctx(), p)
}

type deploymentView struct {
	ID          int64     `json:"id"`
	Environment string    `json:"environment"`
	Status      string    `json:"status"`
	CommitSHA   string    `json:"commit_sha,omitempty"`
	Ref         string    `json:"ref,omitempty"`
	Files       int64     `json:"files"`
	Bytes       int64     `json:"bytes"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

func deploymentViewOf(d db.Deployment) deploymentView {
	return deploymentView{
		ID: d.ID, Environment: d.Environment, Status: d.Status, CommitSHA: d.CommitSha, Ref: d.Ref,
		Files: d.FileCount, Bytes: d.SizeBytes, CreatedBy: d.CreatedBy, CreatedAt: ts(d.CreatedAt),
	}
}

// GET /api/v1/projects/{p}/deployments
func (a *API) listDeployments(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	ds, err := a.Store.ListProjectDeployments(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	out := []deploymentView{}
	for _, d := range ds {
		out = append(out, deploymentViewOf(d))
	}
	return out, nil
}

// POST /api/v1/projects/{p}/rollback {"deployment_id": 0}
func (a *API) rollback(r *request) (any, error) {
	p, err := a.project(r, forge.Write)
	if err != nil {
		return nil, err
	}
	var body struct {
		DeploymentID int64 `json:"deployment_id"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	d, err := a.Deploy.Rollback(r.ctx(), p, body.DeploymentID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"project": p.Name, "url": a.Deploy.EnvironmentURL(p.Name, 0), "deployment": deploymentViewOf(d)}, nil
}

type previewView struct {
	Number       int64     `json:"number"`
	URL          string    `json:"url"`
	DeploymentID *int64    `json:"deployment_id,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// GET /api/v1/projects/{p}/previews
func (a *API) listPreviews(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	pvs, err := a.Store.ListPreviews(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	out := []previewView{}
	for _, v := range pvs {
		out = append(out, previewView{
			Number: v.Number, URL: a.Deploy.EnvironmentURL(p.Name, int(v.Number)), DeploymentID: v.ActiveDeploymentID,
			UpdatedAt: ts(v.UpdatedAt), ExpiresAt: ts(v.UpdatedAt).Add(a.Cfg.Previews.TTL.D()),
		})
	}
	return out, nil
}

// ---- deploy tokens ----

type tokenView struct {
	ID              int64      `json:"id"`
	Repo            string     `json:"repo"`
	Description     string     `json:"description,omitempty"`
	AllowProduction bool       `json:"allow_production"`
	CreatedBy       int64      `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	Token           string     `json:"token,omitempty"`
}

func tokenViewOf(t db.DeployToken) tokenView {
	return tokenView{
		ID: t.ID, Repo: t.Forge + "/" + t.RepoPath, Description: t.Description, AllowProduction: t.AllowProduction == 1,
		CreatedBy: t.CreatedBy, CreatedAt: ts(t.CreatedAt), ExpiresAt: tsp(t.ExpiresAt), LastUsedAt: tsp(t.LastUsedAt),
	}
}

// tokenRepo resolves {p} to a repository and requires admin on it. Unlike other endpoints, {p} may
// name a repository that has no project yet (tokens are created before the first deploy).
func (a *API) tokenRepo(r *request) (forge.Repo, string, error) {
	pr, err := r.human()
	if err != nil {
		return forge.Repo{}, "", err
	}
	ref := strings.Trim(r.PathValue("p"), "/")
	if p, err := projects.Resolve(r.ctx(), a.Store.Queries, ref); err == nil {
		if err := a.Perms.Require(r.ctx(), *pr.Account, repoOf(p), forge.Admin); err != nil {
			return forge.Repo{}, "", err
		}
		return forge.Repo{ID: p.ForgeRepoID, Path: p.RepoPath, NamespaceID: p.NamespaceID, NamespacePath: p.NamespacePath}, p.Forge, nil
	} else if e, ok := apierr.As(err); !ok || e.Code != "project_not_found" {
		return forge.Repo{}, "", err
	}
	host, path, ok := strings.Cut(ref, "/")
	if !ok {
		return forge.Repo{}, "", apierr.NotFound("project_not_found", "project %q not found", ref).
			WithHint("For a repo that hasn't deployed yet, use <forge host>/<owner>/<repo>.")
	}
	host = strings.ToLower(host)
	f, ok := a.Forges[host]
	if !ok {
		return forge.Repo{}, "", apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host)
	}
	tok, _, err := a.Accounts.ForgeToken(r.ctx(), pr.Account.ID, host)
	if err != nil {
		return forge.Repo{}, "", err
	}
	repo, err := f.RepoByPath(r.ctx(), tok, path)
	if errors.Is(err, forge.ErrNotFound) {
		return forge.Repo{}, "", apierr.NotFound("repo_not_found", "%s/%s doesn't exist (or you can't see it)", host, path)
	}
	if err != nil {
		return forge.Repo{}, "", apierr.BadGateway("forge_error", "looking up %s/%s failed: %v", host, path, err)
	}
	if pr.Account.Role != "admin" && repo.Permission < forge.Admin {
		return forge.Repo{}, "", apierr.Forbidden("forbidden", "creating deploy tokens needs admin permission on %s/%s", host, repo.Path)
	}
	return repo, host, nil
}

// GET /api/v1/projects/{p}/tokens
func (a *API) listTokens(r *request) (any, error) {
	repo, host, err := a.tokenRepo(r)
	if err != nil {
		return nil, err
	}
	ts, err := a.Store.ListRepoDeployTokens(r.ctx(), db.ListRepoDeployTokensParams{Forge: host, ForgeRepoID: repo.ID})
	if err != nil {
		return nil, err
	}
	out := []tokenView{}
	for _, t := range ts {
		out = append(out, tokenViewOf(t))
	}
	return out, nil
}

// POST /api/v1/projects/{p}/tokens {"allow_production": false, "expires": "365d", "description": ""}
func (a *API) createToken(r *request) (any, error) {
	repo, host, err := a.tokenRepo(r)
	if err != nil {
		return nil, err
	}
	var body struct {
		AllowProduction bool   `json:"allow_production"`
		Expires         string `json:"expires"`
		Description     string `json:"description"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	var expires *int64
	if body.Expires != "" && body.Expires != "never" {
		d, err := config.ParseDuration(body.Expires)
		if err != nil || d <= 0 {
			return nil, apierr.BadRequest("invalid_expiry", "expires must be a duration like 90d, or \"never\"")
		}
		expires = store.Ptr(a.now().Add(d).Unix())
	}
	allow := int64(0)
	if body.AllowProduction {
		allow = 1
	}
	secret := secretbox.NewToken(auth.DeployTokenPrefix)
	t, err := a.Store.CreateDeployToken(r.ctx(), db.CreateDeployTokenParams{
		TokenHash: secretbox.Hash(secret), Forge: host, ForgeRepoID: repo.ID, RepoPath: repo.Path,
		NamespaceID: repo.NamespaceID, NamespacePath: repo.NamespacePath, Description: body.Description,
		AllowProduction: allow, CreatedBy: r.principal.Account.ID, CreatedAt: a.now().Unix(), ExpiresAt: expires,
	})
	if err != nil {
		return nil, err
	}
	v := tokenViewOf(t)
	v.Token = secret
	r.status = 201
	return v, nil
}

// DELETE /api/v1/tokens/{id}
func (a *API) revokeToken(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	t, err := a.Store.GetDeployToken(r.ctx(), id)
	if store.IsNotFound(err) {
		return nil, apierr.NotFound("token_not_found", "deploy token %d not found", id)
	}
	if err != nil {
		return nil, err
	}
	if err := a.Perms.Require(r.ctx(), *pr.Account, repoOfToken(t), forge.Admin); err != nil {
		return nil, err
	}
	return nil, a.Store.DeleteDeployToken(r.ctx(), id)
}

func repoOfToken(t db.DeployToken) perms.Repo {
	return perms.Repo{Forge: t.Forge, RepoID: t.ForgeRepoID, Path: t.RepoPath}
}

// ---- domains ----

// GET /api/v1/projects/{p}/domain
func (a *API) domainStatus(r *request) (any, error) {
	p, err := a.project(r, forge.Read)
	if err != nil {
		return nil, err
	}
	d, err := a.Store.GetProjectDomain(r.ctx(), p.ID)
	if store.IsNotFound(err) {
		return map[string]any{"project": p.Name, "domain": nil}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"project": p.Name, "domain": a.projectView(r, p, "").Domain, "checked_at": tsp(d.LastCheckedAt)}, nil
}

// POST /api/v1/projects/{p}/domain/recheck
func (a *API) domainRecheck(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	st, err := a.Domains.Recheck(r.ctx(), p)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, apierr.NotFound("no_domain", "%s has no custom domain", p.Name).
			WithHint("Set `domain:` in git-pages.yml and deploy production.")
	}
	return map[string]any{"project": p.Name, "domain": a.projectView(r, p, "").Domain}, nil
}
