package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Register creates a repository's project before its first upload, so its access policies can be
// set first (spec 11.2). name may be empty for the default name. setup runs in the transaction that
// creates the project. A new project's name passes the DNS conflict check like on a first deploy.
func (s *Service) Register(ctx context.Context, repo projects.RepoRef, name string, setup func(q *db.Queries, p db.Project) error) (db.Project, error) {
	ok, err := s.Namespaces.Allowed(ctx, repo.Forge, repo.NamespaceID, repo.NamespacePath)
	if err != nil {
		return db.Project{}, err
	}
	if !ok {
		return db.Project{}, namespaceNotEnabled(repo.Forge, repo.NamespacePath)
	}
	checked := ""
	for {
		var out db.Project
		err := s.Store.Tx(ctx, func(q *db.Queries) error {
			if _, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: repo.Forge, ForgeRepoID: repo.RepoID}); err == nil {
				return apierr.Conflict("project_exists", "%s/%s already has a project", repo.Forge, repo.RepoPath).
					WithHint("Change its settings with: git pages project access")
			}
			p, created, err := projects.Ensure(ctx, q, repo, name, s.Now())
			if err != nil {
				return err
			}
			if !created {
				return apierr.Conflict("project_exists", "%s/%s already has a project", repo.Forge, repo.RepoPath)
			}
			if s.TLS != nil {
				if p.Name != checked {
					return uncheckedName(p.Name)
				}
				if _, err := q.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: p.Name}); err != nil {
					return err
				}
			}
			if setup != nil {
				if err := setup(q, p); err != nil {
					return err
				}
			}
			out, err = q.GetProject(ctx, p.ID)
			return err
		})
		var unchecked uncheckedName
		if errors.As(err, &unchecked) {
			checked = string(unchecked)
			cctx, cancel := context.WithTimeout(ctx, s.provisionTimeout())
			err := s.TLS.CheckProject(cctx, checked)
			cancel()
			if err != nil {
				if _, ok := apierr.As(err); ok {
					return db.Project{}, err
				}
				if errors.Is(err, context.DeadlineExceeded) {
					return db.Project{}, apierr.BadGateway("tls_timeout", "checking the DNS records of %s took longer than %s", checked, s.provisionTimeout().Round(time.Second))
				}
				s.Log.Error("registering a project: DNS conflict check", "name", checked, "err", err)
				return db.Project{}, apierr.BadGateway("tls_unavailable", "checking the DNS records of %s failed", checked)
			}
			continue
		}
		if err == nil && s.TLS != nil {
			s.TLS.Changed()
		}
		return out, err
	}
}
