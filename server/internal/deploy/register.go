package deploy

import (
	"context"
	"errors"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Register creates a repository's project before its first upload, so its access policies can be
// set first (spec 11.2). name may be empty for the default name. setup runs in the transaction that
// creates the project. A new project's name passes the DNS conflict check like on a first deploy.
func (s *Service) Register(ctx context.Context, repo projects.RepoRef, name string, setup func(q *db.Queries, p db.Project) error) (db.Project, error) {
	if err := s.requireNamespace(ctx, repo.Forge, repo.NamespaceID, repo.NamespacePath); err != nil {
		return db.Project{}, err
	}
	exists := apierr.Conflict("project_exists", "%s/%s already has a project", repo.Forge, repo.RepoPath).
		WithHint("Change its settings with: git pages project access")
	var out db.Project
	err := s.ensureChecked(ctx, repo, name, func(q *db.Queries, p db.Project, created bool) error {
		if !created {
			return exists
		}
		if setup != nil {
			if err := setup(q, p); err != nil {
				return err
			}
		}
		var err error
		out, err = q.GetProject(ctx, p.ID)
		return err
	}, func(checked string) error {
		cctx, cancel := context.WithTimeout(ctx, s.provisionTimeout())
		defer cancel()
		if err := s.TLS.CheckProject(cctx, checked); err != nil {
			return s.provisionFailure(ctx, "checking the DNS records of "+checked, "", "", repo, err)
		}
		return s.requireNamespace(ctx, repo.Forge, repo.NamespaceID, repo.NamespacePath)
	})
	if err == nil && s.TLS != nil {
		s.TLS.Changed()
	}
	return out, err
}

// ensureChecked finds or creates repo's project in a transaction and runs inTx there with it. A new
// project's name must have passed the DNS conflict check: until it has, the transaction rolls back,
// check runs for that name (outside any transaction) and the registration is tried again, as another
// name may have been taken meanwhile.
func (s *Service) ensureChecked(ctx context.Context, repo projects.RepoRef, name string,
	inTx func(q *db.Queries, p db.Project, created bool) error, check func(name string) error,
) error {
	checked := ""
	for {
		err := s.Store.Tx(ctx, func(q *db.Queries) error {
			p, created, err := projects.Ensure(ctx, q, repo, name, s.Now())
			if err != nil {
				return err
			}
			if created && s.TLS != nil {
				if p.Name != checked {
					return uncheckedName(p.Name)
				}
				if _, err := q.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: p.Name}); err != nil {
					return err
				}
			}
			return inTx(q, p, created)
		})
		var unchecked uncheckedName
		if !errors.As(err, &unchecked) {
			return err
		}
		checked = string(unchecked)
		if err := check(checked); err != nil {
			return err
		}
	}
}

// provisionFailure turns the error of a DNS or CA step into what the client sees: 504 when it ran
// out of time, 502 when it failed. consequence is appended to the message and hint, if not empty,
// added to both.
func (s *Service) provisionFailure(ctx context.Context, what, consequence, hint string, repo projects.RepoRef, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if _, ok := apierr.As(err); ok {
		return err
	}
	var e *apierr.Error
	if errors.Is(err, context.DeadlineExceeded) {
		e = apierr.GatewayTimeout("tls_timeout", "%s took longer than %s%s", what, s.provisionTimeout(), consequence)
	} else {
		s.Log.Error("provisioning failed", "what", what, "repo", repo.Forge+"/"+repo.RepoPath, "err", err)
		e = apierr.BadGateway("tls_unavailable", "%s failed%s", what, consequence)
	}
	if hint != "" {
		e = e.WithHint("%s", hint)
	}
	return e
}

// requireNamespace checks that the namespace is enabled on this server.
func (s *Service) requireNamespace(ctx context.Context, forge, id, path string) error {
	ok, err := s.Namespaces.Allowed(ctx, forge, id, path)
	if err != nil {
		return err
	}
	if !ok {
		return namespaceNotEnabled(forge, path)
	}
	return nil
}
