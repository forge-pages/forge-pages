package api

import (
	"context"
	"net/http"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func ts(v int64) time.Time { return time.Unix(v, 0).UTC() }

func tsp(v *int64) *time.Time {
	if v == nil {
		return nil
	}
	t := ts(*v)
	return &t
}

// projectExtras are the per-project facts a project view shows besides the project row.
type projectExtras struct {
	previews map[int64]int64     // preview count by project ID
	domains  map[int64]db.Domain // domain claim by project ID
}

// allExtras loads the extras of every project.
func (a *API) allExtras(ctx context.Context) (projectExtras, error) {
	x := projectExtras{previews: map[int64]int64{}, domains: map[int64]db.Domain{}}
	counts, err := a.Store.CountPreviewsByProject(ctx)
	if err != nil {
		return x, err
	}
	for _, c := range counts {
		x.previews[c.ProjectID] = c.Previews
	}
	ds, err := a.Store.ListDomains(ctx)
	if err != nil {
		return x, err
	}
	for _, d := range ds {
		x.domains[d.ProjectID] = d
	}
	return x, nil
}

// extrasOf loads the extras of one project.
func (a *API) extrasOf(ctx context.Context, p db.Project) (projectExtras, error) {
	x := projectExtras{previews: map[int64]int64{}, domains: map[int64]db.Domain{}}
	pvs, err := a.Store.ListPreviews(ctx, p.ID)
	if err != nil {
		return x, err
	}
	x.previews[p.ID] = int64(len(pvs))
	d, err := a.Store.GetProjectDomain(ctx, p.ID)
	if err == nil {
		x.domains[p.ID] = d
	} else if !store.IsNotFound(err) {
		return x, err
	}
	return x, nil
}

func (a *API) projectView(ctx context.Context, p db.Project, perm forge.Permission, x projectExtras) (apitypes.Project, error) {
	v := apitypes.Project{
		Name: p.Name, Forge: p.Forge, Repo: p.RepoPath, RepoID: p.ForgeRepoID, ProductionBranch: p.ProductionBranch,
		URL: a.Deploy.EnvironmentURL(p.Name, 0), ActiveDeployment: p.ActiveDeploymentID, Permission: perm.String(),
		Namespace: p.Forge + "/" + p.NamespacePath, CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
		Previews: int(x.previews[p.ID]),
	}
	var err error
	if v.NamespaceEnabled, err = a.Namespaces.Allowed(ctx, p.Forge, p.NamespaceID, p.NamespacePath); err != nil {
		return v, err
	}
	if d, ok := x.domains[p.ID]; ok {
		v.Domain = a.domainView(p, d)
	}
	return v, nil
}

func (a *API) domainView(p db.Project, d db.Domain) *apitypes.Domain {
	return domainStatusView(a.Domains.StatusOf(p, d))
}

func domainStatusView(st domains.Status) *apitypes.Domain {
	return &apitypes.Domain{
		Domain: st.Domain, Verified: st.Verified, LastError: st.LastError, FailingSince: tsp(st.FailingSince),
		CNAMETarget: st.CNAMETarget, TXTRecord: st.TXTRecord, TXTValue: st.TXTValue,
	}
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
	x, err := a.allExtras(r.ctx())
	if err != nil {
		return nil, err
	}
	out := []apitypes.Project{}
	var lastErr error
	for _, p := range ps {
		res, err := a.Perms.Of(r.ctx(), *pr.Account, repoOf(p))
		p = a.observed(r, p, res)
		if res.Permission >= forge.Read {
			v, err := a.projectView(r.ctx(), p, res.Permission, x)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		} else if err != nil {
			lastErr = err
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

// GET /api/v1/projects/{p}
func (a *API) getProject(r *request) (any, error) {
	p, perm, err := a.projectWithPermission(r, forge.Read)
	if err != nil {
		return nil, err
	}
	return a.fullProjectView(r, p, perm)
}

func (a *API) fullProjectView(r *request, p db.Project, perm forge.Permission) (apitypes.Project, error) {
	x, err := a.extrasOf(r.ctx(), p)
	if err != nil {
		return apitypes.Project{}, err
	}
	return a.projectView(r.ctx(), p, perm, x)
}

// PATCH /api/v1/projects/{p} {"production_branch": "..."}
func (a *API) patchProject(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	var body apitypes.ProjectPatch
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	if body.ProductionBranch != nil {
		if p, err = projects.SetProductionBranch(r.ctx(), a.Store.Queries, p, *body.ProductionBranch, a.Now()); err != nil {
			return nil, err
		}
	}
	return a.fullProjectView(r, p, forge.Admin)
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

// GET /api/v1/projects/{p}/tokens. {p} may name a repository that has no project yet.
func (a *API) listTokens(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	ts, err := a.Tokens.List(r.ctx(), *pr.Account, r.PathValue("p"))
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
	pr, err := r.human()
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
	opts := deploytokens.Options{AllowProduction: body.AllowProduction, Description: body.Description}
	if body.Expires != "" && body.Expires != "never" {
		d, err := config.ParseDuration(body.Expires)
		if err != nil || d <= 0 {
			return nil, apierr.BadRequest("invalid_expiry", "expires must be a duration like 90d, or \"never\"")
		}
		opts.TTL = d
	}
	t, secret, err := a.Tokens.Issue(r.ctx(), *pr.Account, r.PathValue("p"), opts)
	if err != nil {
		return nil, err
	}
	v := tokenViewOf(t)
	v.Token = secret
	r.status = http.StatusCreated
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
	return nil, a.Tokens.Revoke(r.ctx(), *pr.Account, id)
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
	return map[string]any{"project": p.Name, "domain": a.domainView(p, d), "checked_at": tsp(d.LastCheckedAt)}, nil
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
			WithHint("Set `domain:` in forge-pages.yml and deploy production.")
	}
	return map[string]any{"project": p.Name, "domain": domainStatusView(*st)}, nil
}
