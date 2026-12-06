package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/internal/apierr"
	"github.com/forge-pages/forge-pages/internal/config"
	"github.com/forge-pages/forge-pages/internal/oidc"
	"github.com/forge-pages/forge-pages/internal/projects"
	"github.com/forge-pages/forge-pages/internal/serve"
	"github.com/forge-pages/forge-pages/internal/store"
	"github.com/forge-pages/forge-pages/internal/store/db"
)

// Targets.
const (
	TargetAuto       = "auto"
	TargetProduction = "production"
	TargetPreview    = "preview"
)

// NamespaceChecker decides whether a repo's namespace is enabled.
type NamespaceChecker interface {
	Allowed(ctx context.Context, forgeHost, nsID, nsPath string) (bool, error)
}

// DomainApplier applies the repo config's domain on production deploys.
type DomainApplier interface {
	Apply(ctx context.Context, p db.Project, domain string) (string, error)
}

// Service runs deploys and manages deployments.
type Service struct {
	Store      *store.Store
	Cfg        *config.Server
	Namespaces NamespaceChecker
	Domains    DomainApplier
	Log        *slog.Logger
	Now        func() time.Time

	locks   locks
	staging sync.RWMutex // held by uploads while their staging directories are in use
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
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

// Request is the deploy metadata sent by the CLI.
type Request struct {
	Target    string      `json:"target"`
	Preview   int         `json:"preview,omitempty"`
	CommitSHA string      `json:"commit_sha,omitempty"`
	Ref       string      `json:"ref,omitempty"`
	Config    config.Repo `json:"config"`
}

// Result is returned to the CLI.
type Result struct {
	URL          string   `json:"url"`
	Project      string   `json:"project"`
	Environment  string   `json:"environment"`
	DeploymentID int64    `json:"deployment_id"`
	Warnings     []string `json:"warnings,omitempty"`
}

// ResolveTarget applies the authorization rules of spec 3.3 to the requested target.
// It returns the preview number (0 for production).
func ResolveTarget(c Caller, req Request) (int, error) {
	want := req.Target
	if want == "" {
		want = TargetAuto
	}
	switch want {
	case TargetAuto, TargetProduction, TargetPreview:
	default:
		return 0, apierr.BadRequest("invalid_target", "target must be production, preview or auto")
	}
	if req.Preview < 0 {
		return 0, apierr.BadRequest("invalid_preview", "preview number must be positive")
	}
	if c.Token != nil {
		switch {
		case want == TargetPreview || (want == TargetAuto && req.Preview > 0):
			if req.Preview <= 0 {
				return 0, apierr.BadRequest("invalid_preview", "a preview deploy needs a PR number (--preview <n>)")
			}
			return req.Preview, nil
		case c.Token.AllowProduction == 0:
			return 0, apierr.Forbidden("production_not_allowed", "this deploy token may only deploy previews").
				WithHint("Pass --preview <n>, or create a token with --allow-production.")
		}
		return 0, nil
	}
	id := c.CI
	if id.PRNumber > 0 {
		// The PR number comes from the token; nothing in the request can change it.
		if want == TargetProduction {
			return 0, apierr.Forbidden("production_from_pr", "pull request runs (%s) can't deploy production", id.Ref)
		}
		if req.Preview > 0 && req.Preview != id.PRNumber {
			return 0, apierr.Forbidden("preview_mismatch", "this token belongs to PR #%d, not #%d", id.PRNumber, req.Preview)
		}
		return id.PRNumber, nil
	}
	if id.EventName == "pull_request" || id.EventName == "pull_request_target" {
		return 0, apierr.Forbidden("preview_not_allowed", "this pull request token does not identify a preview")
	}
	if want == TargetPreview || (want == TargetAuto && req.Preview > 0) {
		// GitLab tokens don't carry the MR number: trust the CLI inside merge request pipelines (spec 9, Q4).
		if id.ForgeType == config.ForgeGitLab || (id.ForgeType == config.ForgeFake && id.PipelineSource != "") {
			if id.PipelineSource != "merge_request_event" {
				return 0, apierr.Forbidden("preview_not_allowed", "previews need a merge request pipeline (pipeline_source is %q)", id.PipelineSource)
			}
			if req.Preview <= 0 {
				return 0, apierr.BadRequest("invalid_preview", "a preview deploy needs the merge request IID")
			}
			return req.Preview, nil
		}
		return 0, apierr.Forbidden("preview_not_allowed", "this run is not for a pull request (ref %s), so it can't deploy a preview", id.Ref)
	}
	return 0, nil
}

// Deploy authorizes, extracts and activates a deployment.
func (s *Service) Deploy(ctx context.Context, c Caller, req Request, archive io.Reader) (*Result, error) {
	repo := c.Repo()
	ok, err := s.Namespaces.Allowed(ctx, repo.Forge, repo.NamespaceID, repo.NamespacePath)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apierr.Forbidden("namespace_not_enabled", "namespace %s/%s is not enabled on this server", repo.Forge, repo.NamespacePath).
			WithHint("An owner/admin of %s/%s with a forge-pages account can enable it: git pages namespace enable %s/%s",
				repo.Forge, repo.NamespacePath, repo.Forge, repo.NamespacePath)
	}
	pr, err := ResolveTarget(c, req)
	if err != nil {
		return nil, err
	}
	if err := req.Config.Validate(); err != nil {
		return nil, apierr.BadRequest("invalid_config", "%v", err)
	}
	release, err := s.locks.acquire(ctx, repoKey{repo.Forge, repo.RepoID})
	if err != nil {
		return nil, err
	}
	defer release()

	production := pr == 0
	if production && c.CI != nil {
		p, err := s.Store.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: repo.Forge, ForgeRepoID: repo.RepoID})
		if store.IsNotFound(err) {
			p = db.Project{ProductionBranch: "main", Name: repo.Forge + "/" + repo.RepoPath}
		} else if err != nil {
			return nil, err
		}
		if err := checkProductionBranch(c.CI, p); err != nil {
			return nil, err
		}
	}

	p, d, renamed, err := s.publish(ctx, c, req, pr, archive)
	if err != nil {
		return nil, err
	}
	var warnings []string
	if renamed {
		warnings = append(warnings, fmt.Sprintf("project renamed to %q; the old name is released", p.Name))
	}
	if !production && (req.Config.Name != "" && req.Config.Name != p.Name || req.Config.Domain != "") {
		warnings = append(warnings, "name and domain in forge-pages.yml only take effect on production deploys (after merging)")
	}

	if production {
		if note, err := s.Domains.Apply(ctx, p, req.Config.Domain); err != nil {
			s.Log.Error("applying custom domain", "project", p.Name, "err", err)
		} else if note != "" {
			warnings = append(warnings, note)
		}
		if err := s.PruneProduction(ctx, p.ID); err != nil {
			s.Log.Error("pruning production deployments", "err", err)
		}
	} else if err := s.Store.Tx(ctx, func(q *db.Queries) error { return s.prunePreview(ctx, q, p.ID, d.Environment, d.ID) }); err != nil {
		s.Log.Error("pruning preview deployments", "err", err)
	}
	s.Log.Info("deployed", "project", p.Name, "environment", d.Environment, "deployment", d.ID, "files", d.FileCount, "bytes", d.SizeBytes, "by", c.Describe())
	return &Result{URL: s.EnvironmentURL(p.Name, pr), Project: p.Name, Environment: d.Environment, DeploymentID: d.ID, Warnings: warnings}, nil
}

func checkProductionBranch(id *oidc.Identity, p db.Project) error {
	if id.Ref != "refs/heads/"+p.ProductionBranch {
		return apierr.Forbidden("not_production_branch", "production deploys are only allowed from branch %q; this run is for %s", p.ProductionBranch, id.Ref).
			WithHint("A repo admin can change it: git pages project set %s --production-branch <branch>", p.Name)
	}
	return nil
}

// publish stages the upload first, then commits the project, deployment and active pointer together.
func (s *Service) publish(ctx context.Context, c Caller, req Request, pr int, archive io.Reader) (db.Project, db.Deployment, bool, error) {
	var p db.Project
	var d db.Deployment
	s.staging.RLock()
	defer s.staging.RUnlock()
	stagingRoot := filepath.Join(s.Cfg.DataDir, "staging")
	if err := os.MkdirAll(stagingRoot, 0o750); err != nil {
		return p, d, false, err
	}
	staging, err := os.MkdirTemp(stagingRoot, "upload-")
	if err != nil {
		return p, d, false, err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	stats, err := s.extract(archive, staging)
	if err != nil {
		return p, d, false, err
	}
	id, final, err := s.reserveDeployment(ctx)
	if err != nil {
		return p, d, false, err
	}

	cfgJSON, _ := json.Marshal(req.Config)
	var prn *int64
	if pr > 0 {
		prn = store.Ptr(int64(pr))
	}
	ref := req.Ref
	if c.CI != nil {
		ref = c.CI.Ref
	}
	sha := req.CommitSHA
	if c.CI != nil && c.CI.SHA != "" && sha == "" {
		sha = c.CI.SHA
	}
	now := s.now()
	initialName := ""
	if pr == 0 {
		initialName = req.Config.Name
	}
	renamed := false
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		var err error
		p, _, err = projects.Ensure(ctx, q, c.Repo(), initialName, now)
		if err != nil {
			return err
		}
		if pr == 0 && c.CI != nil {
			if err := checkProductionBranch(c.CI, p); err != nil {
				return err
			}
		}
		if initialName != "" && initialName != p.Name {
			p, err = projects.Rename(ctx, q, p, initialName, now)
			if err != nil {
				return err
			}
			renamed = true
		}
		d, err = q.CreateDeployment(ctx, db.CreateDeploymentParams{
			ID: id, ProjectID: p.ID, Environment: projects.EnvironmentName(pr), PreviewNumber: prn,
			CommitSha: sha, Ref: ref, Config: string(cfgJSON), FileCount: int64(stats.Files),
			SizeBytes: stats.Bytes, CreatedBy: c.Describe(), CreatedAt: now.Unix(),
		})
		if err != nil {
			return err
		}
		if err := s.activate(ctx, q, p, d, pr); err != nil {
			return err
		}
		// If the commit fails after the move, GC can remove the directory once it
		// confirms that the deployment row is absent.
		return os.Rename(staging, final)
	})
	return p, d, renamed, err
}

// EnvironmentURL returns the public URL of production (pr=0) or a preview.
func (s *Service) EnvironmentURL(name string, pr int) string {
	host := name + "." + s.Cfg.BaseDomain
	if pr > 0 {
		host = fmt.Sprintf("pr-%d.%s", pr, host)
	}
	return s.Cfg.SiteURL(host)
}

func (s *Service) extract(archive io.Reader, staging string) (Stats, error) {
	lim := Limits{
		MaxExtractedSize: int64(s.Cfg.Limits.MaxExtractedSize), MaxFiles: s.Cfg.Limits.MaxFiles,
		MaxFileSize: int64(s.Cfg.Limits.MaxFileSize), MaxPathLength: s.Cfg.Limits.MaxPathLength,
	}
	stats, err := Extract(archive, staging, lim)
	if err != nil {
		var ee *ExtractError
		if errors.As(err, &ee) {
			if ee.Code == "too_large" || ee.Code == "too_many_files" || ee.Code == "file_too_large" || ee.Code == "upload_too_large" {
				return stats, apierr.TooLarge(ee.Code, "%s", ee.Msg)
			}
			return stats, apierr.BadRequest(ee.Code, "%s", ee.Msg)
		}
		return stats, err
	}
	return stats, nil
}

func (s *Service) reserveDeployment(ctx context.Context) (int64, string, error) {
	if err := os.MkdirAll(filepath.Join(s.Cfg.DataDir, "deployments"), 0o750); err != nil {
		return 0, "", err
	}
	for {
		id, err := s.Store.ReserveDeploymentID(ctx)
		if err != nil {
			return 0, "", err
		}
		final := serve.DeploymentDir(s.Cfg.DataDir, id)
		// Older versions may have left orphan directories above the migrated sequence.
		if _, err := os.Lstat(final); errors.Is(err, os.ErrNotExist) {
			return id, final, nil
		} else if err != nil {
			return 0, "", err
		}
	}
}

func (s *Service) activate(ctx context.Context, q *db.Queries, p db.Project, d db.Deployment, pr int) error {
	now := s.now().Unix()
	if err := q.DeactivateOtherDeployments(ctx, db.DeactivateOtherDeploymentsParams{ProjectID: p.ID, Environment: d.Environment, ID: d.ID}); err != nil {
		return err
	}
	if pr > 0 {
		_, err := q.UpsertPreview(ctx, db.UpsertPreviewParams{ProjectID: p.ID, Number: int64(pr), ActiveDeploymentID: &d.ID, CreatedAt: now, UpdatedAt: now})
		return err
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
		ds, err := q.ListEnvironmentDeployments(ctx, db.ListEnvironmentDeploymentsParams{ProjectID: projectID, Environment: "production"})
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
