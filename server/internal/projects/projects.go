// Package projects resolves projects and manages names, name bindings and the production branch (spec 3.4, 4.2).
package projects

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/projects/naming"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// RepoRef is a repository identified by immutable forge IDs.
type RepoRef struct {
	Forge         string
	RepoID        string
	RepoPath      string
	NamespaceID   string
	NamespacePath string
}

// Resolve finds a project by name ("docs-acme") or repo path ("github.com/acme/docs").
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
		return p, apierr.NotFound("project_not_found", "project %q not found", ref)
	}
	return p, err
}

// Refresh records a repository's current path and namespace, as the forge just reported them, on its
// project (if any) and its deploy tokens. So a project follows its repo across renames and transfers
// even between deploys (spec 2.4), and a deploy token's deploys are checked against the namespace
// the repo is in now.
func Refresh(ctx context.Context, q *db.Queries, r RepoRef, now time.Time) error {
	if r.RepoPath == "" || r.NamespaceID == "" || r.NamespacePath == "" {
		return nil
	}
	p, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: r.Forge, ForgeRepoID: r.RepoID})
	switch {
	case err == nil && (p.RepoPath != r.RepoPath || p.NamespacePath != r.NamespacePath || p.NamespaceID != r.NamespaceID):
		if err := q.UpdateProjectRepo(ctx, db.UpdateProjectRepoParams{
			RepoPath: r.RepoPath, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath, UpdatedAt: now.Unix(), ID: p.ID,
		}); err != nil {
			return err
		}
	case err != nil && !store.IsNotFound(err):
		return err
	}
	return q.UpdateRepoDeployTokens(ctx, db.UpdateRepoDeployTokensParams{
		RepoPath: r.RepoPath, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath, Forge: r.Forge, ForgeRepoID: r.RepoID,
	})
}

// NameTakenError builds the error from spec 4.2.
func NameTakenError(name string, other db.Project) *apierr.Error {
	return apierr.Conflict("name_taken", "project name %q is already used by %s/%s.", name, other.Forge, other.RepoPath).
		WithHint("Set `name: <other-name>` in forge-pages.yml (applies on the next production deploy).")
}

// Ensure returns the project for a repo, creating it on first deploy. initialName is used for new
// projects (the default name, or the repo config's name on a production deploy). The repo path is
// refreshed on every call.
func Ensure(ctx context.Context, q *db.Queries, r RepoRef, initialName string, now time.Time) (db.Project, bool, error) {
	p, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: r.Forge, ForgeRepoID: r.RepoID})
	if err == nil {
		if p.RepoPath != r.RepoPath || p.NamespacePath != r.NamespacePath || p.NamespaceID != r.NamespaceID {
			if err := q.UpdateProjectRepo(ctx, db.UpdateProjectRepoParams{
				RepoPath: r.RepoPath, NamespaceID: r.NamespaceID, NamespacePath: r.NamespacePath, UpdatedAt: now.Unix(), ID: p.ID,
			}); err != nil {
				return p, false, err
			}
			p.RepoPath, p.NamespaceID, p.NamespacePath = r.RepoPath, r.NamespaceID, r.NamespacePath
		}
		return p, false, nil
	}
	if !store.IsNotFound(err) {
		return p, false, err
	}
	name := initialName
	if name == "" {
		name = naming.Default(r.Forge, r.RepoPath)
	}
	if err := naming.Validate(name); err != nil {
		return p, false, apierr.BadRequest("invalid_name", "%v", err).
			WithHint("Set `name: <other-name>` in forge-pages.yml (applies on the next production deploy).")
	}
	if other, err := q.GetProjectByName(ctx, name); err == nil {
		return p, false, NameTakenError(name, other)
	}
	p, err = q.CreateProject(ctx, db.CreateProjectParams{
		Forge: r.Forge, ForgeRepoID: r.RepoID, RepoPath: r.RepoPath, NamespaceID: r.NamespaceID,
		NamespacePath: r.NamespacePath, Name: name, CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	})
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		other, _ := q.GetProjectByName(ctx, name)
		return p, false, NameTakenError(name, other)
	}
	return p, true, err
}

// Rename applies a `name:` override (production deploys only). The old name is released immediately.
func Rename(ctx context.Context, q *db.Queries, p db.Project, name string, now time.Time) (db.Project, error) {
	if name == "" || name == p.Name {
		return p, nil
	}
	if err := naming.Validate(name); err != nil {
		return p, apierr.BadRequest("invalid_name", "%v", err)
	}
	if other, err := q.GetProjectByName(ctx, name); err == nil && other.ID != p.ID {
		return p, NameTakenError(name, other)
	}
	if err := q.SetProjectName(ctx, db.SetProjectNameParams{Name: name, UpdatedAt: now.Unix(), ID: p.ID}); err != nil {
		return p, err
	}
	p.Name = name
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

// EnvironmentName returns "production" or "pr-<n>".
func EnvironmentName(pr int) string {
	if pr > 0 {
		return fmt.Sprintf("pr-%d", pr)
	}
	return "production"
}
