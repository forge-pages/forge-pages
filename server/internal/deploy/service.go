package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/errs"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tokenscope"
)

// StatusActive is the status of the deployment an environment serves; replaced ones are "inactive".
const StatusActive = apitypes.DeploymentActive

// NamespaceChecker decides whether a repo's namespace is enabled.
type NamespaceChecker interface {
	Allowed(ctx context.Context, forgeHost, nsID, nsPath string) (bool, error)
}

// DomainApplier applies the repo config's domains on production deploys and decides which of them
// is the production URL.
type DomainApplier interface {
	Apply(ctx context.Context, p db.Project, domains []string, beforeDNS func()) ([]string, error)
	// Primary picks the active primary from a project's claims; ok is false without one.
	Primary(ctx context.Context, claims []db.Domain) (primary db.Domain, ok bool)
	// ActivePrimary is Primary for callers that haven't loaded the claims.
	ActivePrimary(ctx context.Context, projectID int64) (primary db.Domain, ok bool, err error)
}

// Service runs deploys and manages deployments.
type Service struct {
	Store      *store.Store
	Sites      *sitestore.Store
	Cfg        *config.Server
	Namespaces NamespaceChecker
	Domains    DomainApplier
	// Access resolves the access mode a deploy result reports. Nil reports none.
	Access *access.Service
	TLS    TLS // nil when the server manages no certificates (local HTTP): deploys never wait
	Log    *slog.Logger
	Now    func() time.Time
	// ProvisionTimeout limits the wait for DNS records and certificates. 0 means 5 minutes.
	ProvisionTimeout time.Duration

	locks       locks
	generations generations
}

func (s *Service) provisionTimeout() time.Duration {
	if s.ProvisionTimeout > 0 {
		return s.ProvisionTimeout
	}
	return defaultProvisionTimeout
}

// Caller is the authenticated CI principal of a deploy.
type Caller struct {
	CI    *oidc.Identity
	Token *db.DeployToken
}

// Repo returns the repository the caller may deploy.
func (c Caller) Repo() projects.RepoRef {
	if c.CI != nil {
		return projects.RepoRef{Forge: c.CI.Forge, RepoID: c.CI.RepoID, RepoPath: c.CI.RepoPath, NamespaceID: c.CI.NamespaceID, NamespacePath: c.CI.NamespacePath}
	}
	t := c.Token
	return projects.RepoRef{Forge: t.Forge, RepoID: t.ForgeRepoID, RepoPath: t.RepoPath, NamespaceID: t.NamespaceID, NamespacePath: t.NamespacePath}
}

// Describe identifies the caller in deployment records.
func (c Caller) Describe() string {
	if c.CI != nil {
		return "oidc:" + c.CI.Subject
	}
	return "token:" + strconv.FormatInt(c.Token.ID, 10)
}

// ResolveTarget applies the authorization rules of spec 3.3 to the requested target.
// It returns the preview number (0 for production).
func ResolveTarget(c Caller, req apitypes.DeployRequest) (int, error) {
	want := req.Target
	if want == "" {
		want = apitypes.DeployTargetAuto
	}
	switch want {
	case apitypes.DeployTargetAuto, apitypes.DeployTargetProduction, apitypes.DeployTargetPreview:
	default:
		return 0, apierr.BadRequest("invalid_target", "target must be production, preview or auto")
	}
	if req.Preview < 0 {
		return 0, apierr.BadRequest("invalid_preview", "preview number must be positive")
	}
	wantPreview := want == apitypes.DeployTargetPreview || (want == apitypes.DeployTargetAuto && req.Preview > 0)
	if c.Token != nil {
		return resolveTokenTarget(c.Token, wantPreview, req.Preview)
	}
	return resolveCITarget(c.CI, want == apitypes.DeployTargetProduction, wantPreview, req.Preview)
}

// resolveTokenTarget: project tokens deploy the preview the request names if they have
// preview:deploy (and, when bound to a PR, only that one), or production with production:deploy.
func resolveTokenTarget(t *db.DeployToken, wantPreview bool, preview int) (int, error) {
	if wantPreview {
		if preview <= 0 {
			return 0, apierr.BadRequest("invalid_preview", "a preview deploy needs a PR number (--preview <n>)")
		}
		return preview, tokenscope.Require(t, tokenscope.PreviewDeploy, preview)
	}
	if !tokenscope.Has(t, tokenscope.ProductionDeploy) {
		if tokenscope.Has(t, tokenscope.PreviewDeploy) {
			return 0, apierr.Forbidden("production_not_allowed", "this project token may only deploy previews").
				WithHint("Pass --preview <n>, or create a token with --scope %s.", tokenscope.ProductionDeploy)
		}
		return 0, tokenscope.Require(t, tokenscope.ProductionDeploy, 0)
	}
	return 0, nil
}

// resolveCITarget: CI identity tokens deploy the preview of the pull request they were issued
// for, or production for runs that aren't for a pull request.
func resolveCITarget(id *oidc.Identity, wantProduction, wantPreview bool, preview int) (int, error) {
	if id.PRNumber > 0 {
		// The PR number comes from the token; nothing in the request can change it.
		if wantProduction {
			return 0, apierr.Forbidden("production_from_pr", "pull request runs (%s) can't deploy production", id.Ref)
		}
		if preview > 0 && preview != id.PRNumber {
			return 0, apierr.Forbidden("preview_mismatch", "this token belongs to PR #%d, not #%d", id.PRNumber, preview)
		}
		return id.PRNumber, nil
	}
	if id.PRNumberFromRequest {
		// The token can't carry the number: trust the request inside merge request pipelines (spec 9, Q4).
		switch {
		case wantPreview && !id.MergeRequestPipeline:
			return 0, apierr.Forbidden("preview_not_allowed", "previews need a merge request pipeline (pipeline_source is %q)", id.PipelineSource)
		case wantPreview && preview <= 0:
			return 0, apierr.BadRequest("invalid_preview", "a preview deploy needs the merge request IID")
		case wantPreview:
			return preview, nil
		case id.PullRequest:
			return 0, apierr.Forbidden("production_from_pr", "merge request pipelines can't deploy production")
		}
		return 0, nil
	}
	switch {
	case id.PullRequest:
		return 0, apierr.Forbidden("preview_not_allowed", "this pull request token does not identify a preview")
	case wantPreview:
		return 0, apierr.Forbidden("preview_not_allowed", "this run is not for a pull request (ref %s), so it can't deploy a preview", id.Ref)
	}
	return 0, nil
}

// AuthorizePreviewDelete resolves the project whose preview n a CI caller deletes: the project of
// the caller's own repository, which ref must name unless it is "_". found is false when the
// repository has no project. A CI identity token must be one that may deploy preview n.
func (s *Service) AuthorizePreviewDelete(ctx context.Context, c Caller, ref string, n int) (p db.Project, found bool, err error) {
	repo := c.Repo()
	key := repoKey{repo.Forge, repo.RepoID}
	release, err := s.locks.acquire(ctx, key, operation{})
	if err != nil {
		return p, false, err
	}
	defer release()
	p, err = s.Store.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: repo.Forge, ForgeRepoID: repo.RepoID})
	if store.IsNotFound(err) {
		// A first upload can be checking DNS before the project exists.
		if err := authorizeDelete(c, n); err != nil {
			return p, false, err
		}
		if ref == "_" {
			// PR-bound tokens can exist before a project is registered.
			if _, err := s.Store.DeletePreviewProjectTokens(ctx, db.DeletePreviewProjectTokensParams{
				Forge: repo.Forge, ForgeRepoID: repo.RepoID, PreviewNumber: store.Ptr(int64(n)),
			}); err != nil {
				return p, false, err
			}
			s.generations.invalidate(key, projects.EnvironmentName(n))
		}
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	if ref != "_" {
		named, err := projects.Resolve(ctx, s.Store.Queries, ref)
		if err != nil || named.ID != p.ID {
			return p, false, apierr.Forbidden("forbidden", "this token may only manage %s/%s", repo.Forge, repo.RepoPath)
		}
	}
	if err := authorizeDelete(c, n); err != nil {
		return p, false, err
	}
	return p, true, nil
}

// authorizeDelete: a CI identity token may delete the preview it may deploy, a project token
// needs preview:deploy for that PR.
func authorizeDelete(c Caller, n int) error {
	if c.CI != nil {
		_, err := resolveCITarget(c.CI, false, true, n)
		return err
	}
	return tokenscope.Require(c.Token, tokenscope.PreviewDeploy, n)
}

func namespaceNotEnabled(forge, path string) error {
	return apierr.Forbidden("namespace_not_enabled", "namespace %s/%s is not enabled on this server", forge, path).
		WithHint("An owner/admin of %s/%s with a forge-pages account can enable it: git pages namespace enable %s/%s", forge, path, forge, path)
}

// Deploy authorizes an upload, validates it, registers its project, waits for the DNS records and
// certificates it needs and then publishes it (spec 3.5). progress is called only when the deploy
// has to wait, after archive was read to its end. It may be nil.
func (s *Service) Deploy(ctx context.Context, c Caller, req apitypes.DeployRequest, archive io.Reader, progress func(apitypes.DeployProgress)) (*apitypes.DeployResult, error) {
	repo := c.Repo()
	a := &attempt{
		s: s, caller: c, req: req, repo: repo, progress: progress,
		ctx: ctx, covered: map[coverage]bool{},
	}
	if err := a.namespaceEnabled(repo.NamespaceID, repo.NamespacePath); err != nil {
		return nil, err
	}
	pr, err := ResolveTarget(c, req)
	if err != nil {
		return nil, err
	}
	a.preview, a.env = pr, projects.EnvironmentName(pr)
	if err := req.Config.Validate(); err != nil {
		return nil, apierr.BadRequest("invalid_config", "%v", err)
	}
	a.op = s.locks.newDeploy(a.env)
	defer a.close()
	if err := a.lock(); err != nil {
		return nil, err
	}
	production := pr == 0
	if production && c.CI != nil {
		// Fail before reading the upload. The check is repeated when publishing.
		p, err := projectOrDefault(ctx, s.Store.Queries, repo)
		if err != nil {
			return nil, err
		}
		if err := checkProductionBranch(c.CI, p); err != nil {
			return nil, err
		}
	}

	upload, err := s.Sites.Stage()
	if err != nil {
		return nil, err
	}
	defer upload.Close()
	stats, err := s.extract(archive, upload.Dir)
	if err != nil {
		return nil, err
	}
	// From here on this deploy supersedes earlier ones for the environment.
	a.ctx, a.gen = s.generations.start(ctx, a.key(), a.env)
	if err := a.register(); err != nil {
		return nil, err
	}
	p, err := a.prepare()
	if err != nil {
		return nil, err
	}
	p, d, renamed, err := a.publish(p, upload, stats)
	if err != nil {
		return nil, err
	}

	var warnings []string
	if renamed {
		warnings = append(warnings, fmt.Sprintf("project renamed to %q; the old name is released", p.Name))
	}
	if !production && (req.Config.Name != "" && req.Config.Name != p.Name || len(req.Config.Domains) > 0) {
		warnings = append(warnings, "name and domain in forge-pages.yml only take effect on production deploys (after merging)")
	}

	if production {
		if err := s.PruneProduction(ctx, p.ID); err != nil {
			s.Log.Error("pruning production deployments", "err", err)
		}
		if notes, err := s.Domains.Apply(ctx, p, req.Config.Domains, a.unlock); err != nil {
			s.Log.Error("applying custom domains", "project", p.Name, "err", err)
		} else {
			warnings = append(warnings, notes...)
		}
	} else if err := s.Store.Tx(ctx, func(q *db.Queries) error { return s.prunePreview(ctx, q, p.ID, d.Environment, d.ID) }); err != nil {
		s.Log.Error("pruning preview deployments", "err", err)
	}
	s.Log.Info("deployed", "project", p.Name, "environment", d.Environment, "deployment", d.ID, "files", d.FileCount, "bytes", d.SizeBytes, "by", c.Describe())
	url := s.EnvironmentURL(p.Name, pr)
	if production {
		if url, err = s.ProductionURLOf(ctx, p); err != nil {
			return nil, err
		}
	}
	res := &apitypes.DeployResult{URL: url, Project: p.Name, Environment: d.Environment, DeploymentID: d.ID, Preview: pr, Warnings: warnings}
	if s.Access != nil {
		if res.Access, err = s.Access.EffectiveMode(ctx, p.ID, pr); err != nil {
			s.Log.Error("resolving access mode", "project", p.Name, "err", err)
			res.Access = ""
		}
	}
	return res, nil
}

// projectOrDefault returns the repo's project, or what Ensure would create for it.
func projectOrDefault(ctx context.Context, q *db.Queries, repo projects.RepoRef) (db.Project, error) {
	p, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: repo.Forge, ForgeRepoID: repo.RepoID})
	if store.IsNotFound(err) {
		return db.Project{ProductionBranch: projects.DefaultProductionBranch, Name: repo.Forge + "/" + repo.RepoPath}, nil
	}
	return p, err
}

// checkProductionBranch allows production deploys from the project's production branch only.
func checkProductionBranch(id *oidc.Identity, p db.Project) error {
	if id.Ref != "refs/heads/"+p.ProductionBranch {
		return apierr.Forbidden("not_production_branch", "production deploys are only allowed from branch %q; this run is for %s", p.ProductionBranch, id.Ref).
			WithHint("A repo admin can change it: git pages project set %s --production-branch <branch>", p.Name)
	}
	return nil
}

// ProductionURL is production's public URL given the project's domain claims: its active primary
// custom domain, else its host under the base domain (ADR-0010).
func (s *Service) ProductionURL(ctx context.Context, name string, claims []db.Domain) string {
	if d, ok := s.Domains.Primary(ctx, claims); ok {
		return s.Cfg.SiteURL(d.Domain)
	}
	return s.EnvironmentURL(name, 0)
}

// ProductionURLOf looks up the active primary when the caller hasn't loaded the claims.
func (s *Service) ProductionURLOf(ctx context.Context, p db.Project) (string, error) {
	d, ok, err := s.Domains.ActivePrimary(ctx, p.ID)
	if err != nil {
		return "", err
	}
	if ok {
		return s.Cfg.SiteURL(d.Domain), nil
	}
	return s.EnvironmentURL(p.Name, 0), nil
}

// EnvironmentURL returns the public URL of a preview (pr>0), or of production under the base
// domain (pr=0; see ProductionURL).
func (s *Service) EnvironmentURL(name string, pr int) string {
	return s.Cfg.SiteURL(hosts.Site(name, pr, s.Cfg.BaseDomain))
}

func (s *Service) extract(archive io.Reader, staging string) (Stats, error) {
	lim := Limits{
		MaxExtractedSize: int64(s.Cfg.Limits.MaxExtractedSize), MaxFiles: s.Cfg.Limits.MaxFiles,
		MaxFileSize: int64(s.Cfg.Limits.MaxFileSize), MaxPathLength: s.Cfg.Limits.MaxPathLength,
	}
	stats, err := Extract(archive, staging, lim)
	if err == nil {
		// Read the rest of the request too: a response may start before the deploy is done.
		if _, rerr := io.Copy(io.Discard, archive); rerr != nil {
			err = streamErr(rerr, "reading the upload: %v", rerr)
		}
	}
	if err != nil {
		var ee *ExtractError
		if errors.As(err, &ee) {
			// Tagging keeps the stream error reachable, e.g. an exceeded body limit for the HTTP layer.
			if ee.TooLarge {
				return stats, errs.Tag(apierr.TooLarge(ee.Code, "%s", ee.Msg), ee)
			}
			return stats, errs.Tag(apierr.BadRequest(ee.Code, "%s", ee.Msg), ee)
		}
		return stats, err
	}
	return stats, nil
}

// reserveDeployment reserves the next deployment ID that has no directory yet.
func (s *Service) reserveDeployment(ctx context.Context) (int64, error) {
	for {
		id, err := s.Store.ReserveDeploymentID(ctx)
		if err != nil {
			return 0, err
		}
		if free, err := s.Sites.Free(id); free || err != nil {
			return id, err
		}
	}
}

func (s *Service) activate(ctx context.Context, q *db.Queries, p db.Project, d db.Deployment, pr int) error {
	now := s.Now().Unix()
	if err := q.DeactivateOtherDeployments(ctx, db.DeactivateOtherDeploymentsParams{ProjectID: p.ID, Environment: d.Environment, ID: d.ID}); err != nil {
		return err
	}
	if pr > 0 {
		if err := access.ExpirePendingPreview(ctx, q, p.ID, int64(pr), now); err != nil {
			return err
		}
		if _, err := q.UpsertPreview(ctx, db.UpsertPreviewParams{ProjectID: p.ID, Number: int64(pr), ActiveDeploymentID: &d.ID, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		// A PR policy set before the first deployment now follows the preview's retention.
		return q.ClearPendingAccessPolicy(ctx, db.ClearPendingAccessPolicyParams{ProjectID: p.ID, PreviewNumber: int64(pr)})
	}
	return q.SetProjectActiveDeployment(ctx, db.SetProjectActiveDeploymentParams{ActiveDeploymentID: &d.ID, UpdatedAt: now, ID: p.ID})
}

// prunePreview keeps only the active deployment of a preview.
func (s *Service) prunePreview(ctx context.Context, q *db.Queries, projectID int64, env string, keep int64) error {
	ds, err := q.ListEnvironmentDeployments(ctx, db.ListEnvironmentDeploymentsParams{ProjectID: projectID, Environment: env})
	if err != nil {
		return err
	}
	for _, d := range ds {
		if d.ID != keep {
			if err := q.DeleteDeployment(ctx, d.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// PruneProduction keeps the newest keep_deployments production deployments (always including the active one).
// Files of deleted deployments are removed by the GC's orphan sweep.
func (s *Service) PruneProduction(ctx context.Context, projectID int64) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return err
		}
		ds, err := q.ListEnvironmentDeployments(ctx, db.ListEnvironmentDeploymentsParams{ProjectID: projectID, Environment: projects.Production})
		if err != nil {
			return err
		}
		slots := s.Cfg.Production.KeepDeployments
		hasActive := p.ActiveDeploymentID != nil
		if hasActive {
			slots-- // the active deployment always stays and takes one slot
		}
		for _, d := range ds {
			if hasActive && d.ID == *p.ActiveDeploymentID {
				continue
			}
			if slots > 0 {
				slots--
				continue
			}
			if err := q.DeleteDeployment(ctx, d.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
