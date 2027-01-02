package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/wire"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tokenscope"
)

// inNamespace reports whether the namespace ns passes a filter: it is the one asked for or nested in it.
func inNamespace(filter, ns string) bool {
	return filter == "" || ns == filter || strings.HasPrefix(ns, filter+"/")
}

// projectExtras are the per-project facts a project view shows besides the project row.
type projectExtras struct {
	previews map[int64]int64       // preview count by project ID
	domains  map[int64][]db.Domain // domain claims by project ID, in repo config order
}

// allExtras loads the extras of every project.
func (a *API) allExtras(ctx context.Context) (projectExtras, error) {
	x := projectExtras{previews: map[int64]int64{}, domains: map[int64][]db.Domain{}}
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
		x.domains[d.ProjectID] = append(x.domains[d.ProjectID], d)
	}
	return x, nil
}

// extrasOf loads the extras of one project.
func (a *API) extrasOf(ctx context.Context, p db.Project) (projectExtras, error) {
	x := projectExtras{previews: map[int64]int64{}, domains: map[int64][]db.Domain{}}
	pvs, err := a.Store.ListPreviews(ctx, p.ID)
	if err != nil {
		return x, err
	}
	x.previews[p.ID] = int64(len(pvs))
	if x.domains[p.ID], err = a.Store.ListProjectDomains(ctx, p.ID); err != nil {
		return x, err
	}
	return x, nil
}

func (a *API) projectView(ctx context.Context, p db.Project, perm forge.Permission, x projectExtras) (apitypes.Project, error) {
	v := apitypes.Project{
		Name: p.Name, Forge: p.Forge, Repo: p.RepoPath, RepoID: p.ForgeRepoID, ProductionBranch: p.ProductionBranch,
		URL: a.Deploy.ProductionURL(ctx, p.Name, x.domains[p.ID]), ActiveDeployment: p.ActiveDeploymentID, Permission: perm.String(),
		Namespace: p.Forge + "/" + p.NamespacePath, CreatedAt: store.Time(p.CreatedAt), UpdatedAt: store.Time(p.UpdatedAt),
		Previews: int(x.previews[p.ID]), Links: a.projectLinks(p),
	}
	var err error
	if v.NamespaceEnabled, err = a.Namespaces.Allowed(ctx, p.Forge, p.NamespaceID, p.NamespacePath); err != nil {
		return v, err
	}
	admin := perm >= forge.Admin
	writer := perm >= forge.Write
	v.Capabilities = wire.Capabilities{Update: admin, Delete: admin, ManageTokens: admin, ManageAccess: admin, ManagePreviews: writer, Rollback: writer, Deploy: writer && v.NamespaceEnabled}
	v.Domains = a.domainViews(ctx, p, x.domains[p.ID])
	v.ProductionTLS, v.PreviewTLS = a.projectTLS(p)
	if a.Access != nil {
		prod, previews, _, err := a.accessViews(ctx, p)
		if err != nil {
			return v, err
		}
		v.ProductionAccess, v.PreviewAccess = &prod, &previews
	}
	return v, nil
}

func (a *API) projectLinks(p db.Project) apitypes.ProjectLinks {
	links := a.Forges.Links(p.Forge)
	return apitypes.ProjectLinks{
		Repository: links.Repo(p.RepoPath), Namespace: links.Owner(p.NamespacePath),
		ProductionBranch: links.Branch(p.RepoPath, p.ProductionBranch),
	}
}

func (a *API) domainViews(ctx context.Context, p db.Project, ds []db.Domain) []apitypes.Domain {
	out := make([]apitypes.Domain, 0, len(ds))
	for _, st := range a.Domains.Statuses(ctx, p, ds) {
		out = append(out, a.domainStatusView(st))
	}
	return out
}

func (a *API) domainStatusView(st domains.Status) apitypes.Domain {
	return apitypes.Domain{
		Domain: st.Domain, Primary: st.Primary, Verified: st.Verified, CheckedAt: store.TimePtr(st.LastCheckedAt),
		LastError: st.LastError, FailingSince: store.TimePtr(st.FailingSince), NeedsTXT: st.NeedsTXT, NeedsRouting: st.NeedsRouting,
		CNAMETarget: st.CNAMETarget, TXTRecord: st.TXTRecord, TXTValue: st.TXTValue, TLS: a.domainTLS(st),
	}
}

// GET /api/v1/projects: projects the caller can read. Visibility is a live forge permission per
// project, so the rows are filtered and paged in memory (spec 13.2); only the requested page is
// rendered in full.
func (a *API) listProjects(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	ps, err := a.Store.ListProjects(r.ctx())
	if err != nil {
		return nil, err
	}
	type visible struct {
		project db.Project
		perm    forge.Permission
	}
	q := r.URL.Query()
	byName := map[string]visible{}
	rows := []apitypes.Project{}
	var lastErr error
	readable := 0 // before filters: a filter that matches nothing is an empty page, not an error
	repos := make([]perms.Repo, len(ps))
	for i, p := range ps {
		repos[i] = repoOf(p)
	}
	permissions := a.Perms.OfAll(r.ctx(), *pr.Account, repos)
	for i, p := range ps {
		res, err := permissions[i].Result, permissions[i].Err
		p = a.observed(r, p, res)
		if res.Permission < forge.Read {
			if err != nil {
				lastErr = err
			}
			continue
		}
		readable++
		// Only what the filters, search and sort keys need (see projectRows).
		v := apitypes.Project{Name: p.Name, Forge: p.Forge, Repo: p.RepoPath, Namespace: p.Forge + "/" + p.NamespacePath, CreatedAt: store.Time(p.CreatedAt), UpdatedAt: store.Time(p.UpdatedAt)}
		if q.Get("forge") != "" && q.Get("forge") != v.Forge || !inNamespace(q.Get("namespace"), v.Namespace) {
			continue
		}
		if mode := q.Get("access"); mode != "" {
			if a.Access == nil {
				continue
			}
			prod, _, _, err := a.accessViews(r.ctx(), p)
			if err != nil {
				return nil, err
			}
			if prod.Effective != mode {
				continue
			}
		}
		rows = append(rows, v)
		byName[p.Name] = visible{p, res.Permission}
	}
	if readable == 0 && lastErr != nil {
		return nil, lastErr
	}
	result, err := page(r, rows, projectRows)
	if err != nil || len(result.Items) == 0 {
		return result, err
	}
	x, err := a.allExtras(r.ctx())
	if err != nil {
		return nil, err
	}
	for i, v := range result.Items {
		p := byName[v.Name]
		if result.Items[i], err = a.projectView(r.ctx(), p.project, p.perm, x); err != nil {
			return nil, err
		}
	}
	return result, nil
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
	v, err := a.projectView(r.ctx(), p, perm, x)
	if err != nil || v.ProductionAccess == nil {
		return v, err
	}
	v.RepoPrivate = a.repoPrivate(r.ctx(), p)
	warnAccess(v.ProductionAccess, "production is", p, v.RepoPrivate)
	warnAccess(v.PreviewAccess, "previews are", p, v.RepoPrivate)
	return v, nil
}

// PATCH /api/v1/projects/{p} {"production_branch": "...", "production_access": {...}, "preview_access": {...}}
func (a *API) patchProject(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	var body apitypes.ProjectPatch
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	u, err := a.prepareAccess(r.ctx(), body.ProductionAccess, body.PreviewAccess)
	if err != nil {
		return nil, err
	}
	err = a.Store.Tx(r.ctx(), func(q *db.Queries) error {
		if body.ProductionBranch != nil {
			if p, err = projects.SetProductionBranch(r.ctx(), q, p, *body.ProductionBranch, a.Now()); err != nil {
				return err
			}
		}
		return a.applyAccess(r.ctx(), q, p, u, accountRef(pr.Account))
	})
	if err != nil {
		return nil, err
	}
	v, err := a.fullProjectView(r, p, forge.Admin)
	if err != nil {
		return nil, err
	}
	return u.result(v), nil
}

// DELETE /api/v1/projects/{p}
func (a *API) deleteProject(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	return nil, a.Deploy.DeleteProject(r.ctx(), p)
}

// deploymentView renders a deployment of p. Its links follow the repository when that moves.
func (a *API) deploymentView(p db.Project, d db.Deployment) apitypes.Deployment {
	links := a.Forges.Links(p.Forge)
	v := apitypes.Deployment{
		ID: d.ID, Environment: d.Environment, Status: d.Status, CommitSHA: d.CommitSha, Ref: d.Ref,
		Files: d.FileCount, Bytes: d.SizeBytes, CreatedBy: d.CreatedBy, CreatedAt: store.Time(d.CreatedAt),
		Links: apitypes.DeploymentLinks{Commit: links.Commit(p.RepoPath, d.CommitSha), Ref: links.Ref(p.RepoPath, d.Ref)},
	}
	if d.PreviewNumber != nil {
		v.Links.PullRequest = links.Pull(p.RepoPath, strconv.FormatInt(*d.PreviewNumber, 10))
	}
	if d.Ci == "" {
		return v
	}
	var ci oidc.Run
	if err := json.Unmarshal([]byte(d.Ci), &ci); err != nil {
		a.Log.Error("reading a deployment's CI run", "deployment", d.ID, "err", err)
		return v
	}
	v.CI = &apitypes.DeploymentCI{
		Issuer: ci.Issuer, Subject: ci.Subject, Event: ci.Event, RunID: ci.ID, RunNumber: ci.Number, RunAttempt: ci.Attempt,
		Workflow: ci.Workflow, Actor: ci.Actor,
	}
	run := forge.Run{ID: ci.ID, Number: ci.Number, Attempt: ci.Attempt, File: ci.WorkflowFile, SHA: ci.WorkflowSHA}
	v.Links.Run, v.Links.Workflow, v.Links.Actor = links.Run(p.RepoPath, run), links.Workflow(p.RepoPath, run), links.User(ci.Actor)
	return v
}

// GET /api/v1/projects/{p}/deployments
func (a *API) listDeployments(r *request) (any, error) {
	p, perm, err := a.projectWithPermission(r, forge.Read)
	if err != nil {
		return nil, err
	}
	ds, err := a.Store.ListProjectDeployments(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	out := []apitypes.Deployment{}
	for _, d := range ds {
		out = append(out, a.deploymentFor(p, d, perm))
	}
	return page(r, out, deploymentRows)
}

// POST /api/v1/projects/{p}/rollback {"deployment_id": 0}
func (a *API) rollback(r *request) (any, error) {
	p, err := a.project(r, forge.Write)
	if err != nil {
		return nil, err
	}
	var body apitypes.RollbackRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	d, err := a.Deploy.Rollback(r.ctx(), p, body.DeploymentID)
	if err != nil {
		return nil, err
	}
	url, err := a.Deploy.ProductionURLOf(r.ctx(), p)
	if err != nil {
		return nil, err
	}
	return apitypes.RollbackResult{Project: p.Name, URL: url, Deployment: a.deploymentView(p, d)}, nil
}

// GET /api/v1/projects/{p}/previews; deployed=true leaves out pending overrides.
func (a *API) listPreviews(r *request) (any, error) {
	p, perm, err := a.projectWithPermission(r, forge.Read)
	if err != nil {
		return nil, err
	}
	pvs, err := a.Store.ListPreviews(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	rows, err := a.Store.ListProjectAccessPolicies(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	out := []apitypes.Preview{}
	caps := wire.Capabilities{Delete: perm >= forge.Write, ManageAccess: perm >= forge.Write}
	accessOf := a.accessViewer(r.ctx(), p, rows)
	pullURL := func(n int64) string { return a.Forges.Links(p.Forge).Pull(p.RepoPath, strconv.FormatInt(n, 10)) }
	deployed := map[int64]bool{}
	for _, v := range pvs {
		deployed[v.Number] = true
	}
	pending := rows
	if r.URL.Query().Get("deployed") == "true" {
		pending = nil
	}
	for _, row := range pending {
		// A pending override is listed until its preview deploys; then the preview row shows it.
		if row.Target == access.TargetPreview && row.PendingUntil != nil && *row.PendingUntil > a.Now().Unix() && a.Access != nil && !deployed[row.PreviewNumber] {
			view := accessOf(access.Target{Kind: access.TargetPreview, Preview: int(row.PreviewNumber)})
			out = append(out, apitypes.Preview{Capabilities: caps, Number: row.PreviewNumber, PullRequestURL: pullURL(row.PreviewNumber), Access: &view, UpdatedAt: store.Time(row.UpdatedAt), ExpiresAt: store.Time(*row.PendingUntil)})
		}
	}
	for _, v := range pvs {
		pv := apitypes.Preview{
			Capabilities: caps,
			Number:       v.Number, URL: a.Deploy.EnvironmentURL(p.Name, int(v.Number)), DeploymentID: v.ActiveDeploymentID,
			PullRequestURL: pullURL(v.Number),
			UpdatedAt:      store.Time(v.UpdatedAt), ExpiresAt: store.Time(v.UpdatedAt).Add(a.Cfg.Previews.TTL.D()),
		}
		if a.Access != nil {
			view := accessOf(access.Target{Kind: access.TargetPreview, Preview: int(v.Number)})
			pv.Access = &view
		}
		out = append(out, pv)
	}
	return page(r, out, previewRows)
}

// ---- project tokens ----

func (a *API) tokenView(t db.DeployToken) apitypes.ProjectToken {
	v := apitypes.ProjectToken{
		Capabilities: wire.Capabilities{Delete: true},
		ID:           t.ID, Repo: t.Forge + "/" + t.RepoPath, Description: t.Description, Scopes: tokenscope.Of(&t), Preview: t.PreviewNumber,
		CreatedBy: t.CreatedBy, CreatedAt: store.Time(t.CreatedAt), ExpiresAt: store.TimePtr(t.ExpiresAt), LastUsedAt: store.TimePtr(t.LastUsedAt),
	}
	if t.PreviewNumber != nil {
		v.PullRequestURL = a.Forges.Links(t.Forge).Pull(t.RepoPath, strconv.FormatInt(*t.PreviewNumber, 10))
	}
	return v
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
	out := []apitypes.ProjectToken{}
	for _, t := range ts {
		out = append(out, a.tokenView(t))
	}
	return page(r, out, tokenRows)
}

// POST /api/v1/projects/{p}/tokens {"scopes": ["preview:deploy"], "preview": 42, "expires": "365d", "description": ""}
func (a *API) createToken(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	body, err := decodeTokenCreate(r)
	if err != nil {
		return nil, err
	}
	opts := deploytokens.Options{Scopes: body.Scopes, Preview: body.Preview, Description: body.Description}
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
	v := a.tokenView(t)
	v.Token = secret
	r.status = http.StatusCreated
	return v, nil
}

// decodeTokenCreate reads a TokenCreateRequest, telling omitted fields from explicit values: an
// omitted "scopes" means the default scopes and an omitted "preview" an unbound token (what Go
// clients send with omitempty), but an explicit null, empty list, zero or other invalid value is
// rejected rather than widened to those defaults. "allow_production" was removed with the
// protection release and is rejected in any form, even false (spec 11.5).
func decodeTokenCreate(r *request) (apitypes.TokenCreateRequest, error) {
	var raw struct {
		Scopes          json.RawMessage `json:"scopes"`
		Preview         json.RawMessage `json:"preview"`
		Expires         string          `json:"expires"`
		Description     string          `json:"description"`
		AllowProduction json.RawMessage `json:"allow_production"`
	}
	var out apitypes.TokenCreateRequest
	if err := r.decode(&raw); err != nil {
		return out, err
	}
	if raw.AllowProduction != nil {
		return out, apierr.BadRequest("obsolete_production_flag", "allow_production was replaced by scopes").
			WithHint("Request the scopes explicitly, e.g. \"scopes\": [\"preview:deploy\", \"production:deploy\"].")
	}
	out.Expires, out.Description = raw.Expires, raw.Description
	if raw.Scopes != nil {
		if err := json.Unmarshal(raw.Scopes, &out.Scopes); err != nil || len(out.Scopes) == 0 {
			return out, apierr.BadRequest("invalid_scope", "scopes must be a non-empty list of scopes; omit it for the default %v", apitypes.DefaultTokenScopes)
		}
	}
	if raw.Preview != nil {
		if err := json.Unmarshal(raw.Preview, &out.Preview); err != nil || out.Preview <= 0 {
			return out, apierr.BadRequest("invalid_preview", "preview must be a positive pull/merge request number; omit it for a token that isn't bound to one")
		}
	}
	return out, nil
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
	ds, err := a.Store.ListProjectDomains(r.ctx(), p.ID)
	if err != nil {
		return nil, err
	}
	return apitypes.DomainStatus{Project: p.Name, Domains: a.domainViews(r.ctx(), p, ds), ServerAddresses: a.Domains.ServerAddresses(r.ctx())}, nil
}

// POST /api/v1/projects/{p}/domain/recheck
func (a *API) domainRecheck(r *request) (any, error) {
	p, err := a.project(r, forge.Admin)
	if err != nil {
		return nil, err
	}
	var req apitypes.DomainRecheckRequest
	if err := r.decode(&req); err != nil {
		return nil, err
	}
	sts, err := a.Domains.Recheck(r.ctx(), p, req.Domain)
	if err != nil {
		return nil, err
	}
	if len(sts) == 0 && req.Domain != "" {
		return nil, apierr.NotFound("no_domain", "%s is not a custom domain of %s", req.Domain, p.Name).
			WithHint("Add it to `domains:` in forge-pages.yml and deploy production.")
	}
	if len(sts) == 0 {
		return nil, apierr.NotFound("no_domain", "%s has no custom domain", p.Name).
			WithHint("Set `domains:` in forge-pages.yml and deploy production.")
	}
	out := apitypes.DomainStatus{Project: p.Name, Domains: make([]apitypes.Domain, 0, len(sts)), ServerAddresses: a.Domains.ServerAddresses(r.ctx())}
	for _, st := range sts {
		out.Domains = append(out.Domains, a.domainStatusView(st))
	}
	return out, nil
}
