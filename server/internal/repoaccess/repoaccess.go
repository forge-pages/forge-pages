// Package repoaccess resolves the repository an account manages and requires admin permission on
// it, for what may come before the repository has a project: project tokens and project
// registration.
package repoaccess

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Service resolves repositories.
type Service struct {
	Store    *store.Store
	Creds    *creds.Service
	Perms    *perms.Service
	Observer *projects.Observer
}

// Repo is a repository on a configured forge.
type Repo struct {
	Forge string
	forge.Repo
}

// Require checks admin permission on a repository, recording the repository as observed.
func (s *Service) Require(ctx context.Context, acc db.Account, r perms.Repo) error {
	res, err := s.Perms.Require(ctx, acc, r, forge.Admin)
	if res.Observed != nil {
		s.Observer.Observe(ctx, *res.Observed)
	}
	return err
}

// Admin resolves ref, a project name or <forge host>/<repo path>, to a repository and requires admin
// on it. action names what needs it in the error. With live set, the repository is read from the forge
// even when it has a project, so what is bound to it binds to its current owner.
func (s *Service) Admin(ctx context.Context, acc db.Account, ref, action string, live bool) (Repo, error) {
	ref = strings.Trim(ref, "/")
	p, err := projects.Resolve(ctx, s.Store.Queries, ref)
	switch {
	case err == nil && live:
		return s.forgeRepo(ctx, acc, action, p.Forge, p.ForgeRepoID, p.RepoPath)
	case err == nil:
		if err := s.Require(ctx, acc, perms.Repo{Forge: p.Forge, RepoID: p.ForgeRepoID, Path: p.RepoPath}); err != nil {
			return Repo{}, err
		}
		return Repo{Forge: p.Forge, Repo: forge.Repo{ID: p.ForgeRepoID, Path: p.RepoPath, NamespaceID: p.NamespaceID, NamespacePath: p.NamespacePath}}, nil
	case !errors.Is(err, projects.ErrNotFound):
		return Repo{}, err
	}
	host, path, ok := strings.Cut(ref, "/")
	if !ok {
		return Repo{}, projects.NotFound()
	}
	return s.forgeRepo(ctx, acc, action, strings.ToLower(host), "", path)
}

// forgeRepo reads a repository from the forge, by ID when known, else by path, and requires admin
// on it: server admins, or an identity of the account with admin permission.
func (s *Service) forgeRepo(ctx context.Context, acc db.Account, action, host, id, path string) (Repo, error) {
	f, err := s.Creds.Forge(host)
	if err != nil {
		return Repo{}, err
	}
	host = f.Host()
	serverAdmin := acc.Role == accounts.RoleAdmin
	if id != "" && serverAdmin {
		if repo, err := f.RepoByID(ctx, "", id); err == nil && repo.ID == id && repo.NamespaceID != "" {
			return Repo{Forge: host, Repo: repo}, nil
		}
	}
	look, err := s.Creds.BestRepo(ctx, acc.ID, host, func(ctx context.Context, f forge.Forge, token string) (forge.Repo, error) {
		var repo forge.Repo
		var err error
		if id != "" {
			repo, err = f.RepoByID(ctx, token, id)
		} else {
			repo, err = f.RepoByPath(ctx, token, path)
		}
		if err == nil && (repo.ID == "" || repo.NamespaceID == "" || (id != "" && repo.ID != id)) {
			err = forge.ErrNotFound // not a usable answer
		}
		return repo, err
	})
	s.Perms.Forget(acc.ID, host, cmp.Or(id, look.Repo.ID)) // this answer is newer
	if errors.Is(err, creds.ErrNoForgeIdentity) {
		return Repo{}, projects.NotFound()
	}
	if err != nil {
		return Repo{}, err
	}
	enough := look.Found && (look.Repo.Permission >= forge.Admin || serverAdmin)
	if !enough && look.Err != nil {
		return Repo{}, look.Err // an identity we couldn't use might have access
	}
	if !look.Found || (!serverAdmin && look.Repo.Permission == forge.None) {
		return Repo{}, projects.NotFound()
	}
	if !enough {
		return Repo{}, apierr.Forbidden("forbidden", "%s needs admin permission on %s/%s", action, host, look.Repo.Path)
	}
	return Repo{Forge: host, Repo: look.Repo}, nil
}
