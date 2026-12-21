// Package projects resolves projects and manages names, name bindings and the production branch (spec 3.4, 4.2).
package projects

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/errs"
	"github.com/forge-pages/forge-pages/server/internal/projects/naming"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// DefaultProductionBranch is the production branch of a new project.
const DefaultProductionBranch = "main"

// Production is the environment name of a project's production.
const Production = apitypes.EnvironmentProduction

// ErrNotFound marks a project_not_found error.
var ErrNotFound = errors.New("project not found")

// NotFound hides the distinction between absent and unreadable projects.
func NotFound() *apierr.Error {
	return apierr.NotFound("project_not_found", "project not found")
}

// ErrNameUnavailable marks a name that is taken or invalid, so another one can be tried.
var ErrNameUnavailable = errors.New("project name unavailable")

// RepoRef is a repository identified by immutable forge IDs.
type RepoRef struct {
	Forge         string
	RepoID        string
	RepoPath      string
	NamespaceID   string
	NamespacePath string
}

// Resolve finds a project by name ("docs") or repo path ("github.com/acme/docs").
func Resolve(ctx context.Context, q *db.Queries, ref string) (db.Project, error) {
	ref = strings.Trim(ref, "/")
	var p db.Project
	var err error
	if host, path, ok := strings.Cut(ref, "/"); ok {
		p, err = q.GetProjectByPath(ctx, db.GetProjectByPathParams{Forge: strings.ToLower(host), Path: path})
	} else {
		p, err = q.GetProjectByName(ctx, strings.ToLower(ref))
	}
	if store.IsNotFound(err) {
		return p, errs.Tag(NotFound(), ErrNotFound)
	}
	return p, err
}

// Refresh records the repository's current path and namespace on its project, and returns the
// project if there is one. Project tokens follow path changes within their original namespace.
// Transfers require new tokens.
func Refresh(ctx context.Context, q *db.Queries, r RepoRef, now time.Time) (p db.Project, found bool, err error) {
	if r.RepoPath == "" || r.NamespaceID == "" || r.NamespacePath == "" {
		return p, false, nil
	}
	p, err = q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: r.Forge, ForgeRepoID: r.RepoID})
	switch {
	case err == nil:
		found = true
		if err := syncRepo(ctx, q, &p, r, now); err != nil {
			return p, found, err
		}
	case !store.IsNotFound(err):
		return p, false, err
	}
	return p, found, q.UpdateRepoDeployTokens(ctx, db.UpdateRepoDeployTokensParams{
		RepoPath: r.RepoPath, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath, Forge: r.Forge, ForgeRepoID: r.RepoID,
	})
}

// Observer records repositories as the forge returned them during permission checks, so projects
// follow renames and transfers (spec 2.4).
type Observer struct {
	Store *store.Store
	Log   *slog.Logger
	Now   func() time.Time
}

// Observe refreshes the repository's project and project tokens and returns the project, if any.
// Failures are logged: the caller's action doesn't depend on them.
func (o *Observer) Observe(ctx context.Context, r RepoRef) (db.Project, bool) {
	p, found, err := Refresh(ctx, o.Store.Queries, r, o.Now())
	if err != nil {
		o.Log.Warn("refreshing a project's repository", "forge", r.Forge, "repo", r.RepoPath, "err", err)
		return p, false
	}
	return p, found
}

// syncRepo records the repository's current path and namespace on p if they changed.
func syncRepo(ctx context.Context, q *db.Queries, p *db.Project, r RepoRef, now time.Time) error {
	if p.RepoPath == r.RepoPath && p.NamespacePath == r.NamespacePath && p.NamespaceID == r.NamespaceID {
		return nil
	}
	if err := q.UpdateProjectRepo(ctx, db.UpdateProjectRepoParams{
		RepoPath: r.RepoPath, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath, UpdatedAt: now.Unix(), ID: p.ID,
	}); err != nil {
		return err
	}
	p.RepoPath, p.NamespaceID, p.NamespacePath = r.RepoPath, r.NamespaceID, r.NamespacePath
	p.UpdatedAt = now.Unix()
	return nil
}

const nameHint = "Set `name: <other-name>` in forge-pages.yml (applies on the next production deploy)."

// unavailable explains why name can't be bound or reserved: the project that holds it, or is being
// renamed to it.
func unavailable(ctx context.Context, q *db.Queries, name string) error {
	other, err := q.GetProjectByName(ctx, name)
	if store.IsNotFound(err) {
		var r db.NameReservation
		if r, err = q.GetReservationByName(ctx, name); err == nil {
			other, err = q.GetProject(ctx, r.ProjectID)
		}
	}
	if err != nil {
		return err
	}
	return nameTaken(name, other)
}

// nameTaken builds the error from spec 4.2.
func nameTaken(name string, other db.Project) error {
	return errs.Tag(apierr.Conflict("name_taken", "project name %q is already used by %s/%s.", name, other.Forge, other.RepoPath).
		WithHint("%s", nameHint), ErrNameUnavailable)
}

func invalidName(err error) error {
	return errs.Tag(apierr.BadRequest("invalid_name", "%v", err), ErrNameUnavailable)
}

// Ensure returns the project for a repo, creating it on first deploy. initialName is used for new
// projects (the repo config's name on a production deploy); if empty, the first free default name
// is used ("<repo>", else "<repo>-<owner>"). The repo path is refreshed on every call.
func Ensure(ctx context.Context, q *db.Queries, r RepoRef, initialName string, now time.Time) (p db.Project, created bool, err error) {
	p, err = q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: r.Forge, ForgeRepoID: r.RepoID})
	if err == nil {
		return p, false, syncRepo(ctx, q, &p, r, now)
	}
	if !store.IsNotFound(err) {
		return p, false, err
	}
	if initialName != "" {
		return create(ctx, q, r, initialName, now)
	}
	// Default names: the first free one wins.
	for _, name := range naming.Defaults(r.Forge, r.RepoPath) {
		p, created, err = create(ctx, q, r, name, now)
		if !errors.Is(err, ErrNameUnavailable) {
			break
		}
	}
	return p, created, err
}

func create(ctx context.Context, q *db.Queries, r RepoRef, name string, now time.Time) (db.Project, bool, error) {
	var p db.Project
	if err := naming.Validate(name); err != nil {
		return p, false, errs.Tag(apierr.BadRequest("invalid_name", "%v", err).WithHint("%s", nameHint), ErrNameUnavailable)
	}
	if other, err := q.GetProjectByName(ctx, name); err == nil {
		return p, false, nameTaken(name, other)
	}
	p, err := q.CreateProject(ctx, db.CreateProjectParams{
		Forge: r.Forge, ForgeRepoID: r.RepoID, RepoPath: r.RepoPath, NamespaceID: r.NamespaceID,
		NamespacePath: r.NamespacePath, Name: name, ProductionBranch: DefaultProductionBranch,
		CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	})
	if store.IsUniqueViolation(err) {
		return p, false, unavailable(ctx, q, name)
	}
	return p, true, err
}

// Reserve holds name for a project that is being renamed to it, so nobody else can take the name
// while its certificates are prepared. store.CommitRename or store.ReleaseReservation ends it.
func Reserve(ctx context.Context, q *db.Queries, p db.Project, name string, now time.Time) (db.NameReservation, error) {
	if err := naming.Validate(name); err != nil {
		return db.NameReservation{}, invalidName(err)
	}
	r, err := store.ReserveName(ctx, q, p.ID, name, now.Unix())
	if store.IsUniqueViolation(err) {
		return r, unavailable(ctx, q, name)
	}
	return r, err
}

// Rename applies a `name:` override (production deploys only). The old name is released
// immediately. With managed TLS the name is reserved and prepared first, see Reserve.
func Rename(ctx context.Context, q *db.Queries, p db.Project, name string, now time.Time) (db.Project, error) {
	if name == "" || name == p.Name {
		return p, nil
	}
	if err := naming.Validate(name); err != nil {
		return p, invalidName(err)
	}
	if other, err := q.GetProjectByName(ctx, name); err == nil && other.ID != p.ID {
		return p, nameTaken(name, other)
	}
	err := q.SetProjectName(ctx, db.SetProjectNameParams{Name: name, UpdatedAt: now.Unix(), ID: p.ID})
	if store.IsUniqueViolation(err) {
		return p, unavailable(ctx, q, name)
	}
	if err != nil {
		return p, err
	}
	p.Name = name
	return p, nil
}

// SetProductionBranch changes a project's production branch. A refs/heads/ prefix is stripped.
func SetProductionBranch(ctx context.Context, q *db.Queries, p db.Project, branch string, now time.Time) (db.Project, error) {
	branch = strings.TrimPrefix(branch, "refs/heads/")
	if err := ValidBranch(branch); err != nil {
		return p, err
	}
	if err := q.SetProductionBranch(ctx, db.SetProductionBranchParams{ProductionBranch: branch, UpdatedAt: now.Unix(), ID: p.ID}); err != nil {
		return p, err
	}
	p.ProductionBranch, p.UpdatedAt = branch, now.Unix()
	return p, nil
}

// ValidBranch checks a production branch name (git check-ref-format, roughly).
func ValidBranch(b string) error {
	if b == "" || strings.HasPrefix(b, "refs/") || strings.HasPrefix(b, "-") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".lock") || strings.Contains(b, "..") || strings.ContainsAny(b, " ~^:?*[\\\x00\x7f") {
		return apierr.BadRequest("invalid_branch", "%q is not a valid branch name", b)
	}
	return nil
}

// EnvironmentName returns "production", or for a preview its host label "pr-<n>".
func EnvironmentName(pr int) string {
	if pr > 0 {
		return apitypes.PreviewEnvironment(pr)
	}
	return Production
}
