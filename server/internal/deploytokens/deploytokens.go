// Package deploytokens issues, lists and revokes deploy tokens: long-lived secrets scoped to one
// repository, for CI systems without CI identity tokens (spec 3.2). Managing them needs admin
// permission on the repository.
package deploytokens

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Prefix marks deploy tokens.
const Prefix = "fp_"

// Service manages deploy tokens.
type Service struct {
	Store    *store.Store
	Creds    *creds.Service
	Perms    *perms.Service
	Observer *projects.Observer
	Now      func() time.Time
}

// Repo is the repository tokens are scoped to.
type Repo struct {
	Forge string
	forge.Repo
}

// Options of a new token.
type Options struct {
	AllowProduction bool
	TTL             time.Duration // 0: never expires
	Description     string
}

// List returns the tokens of a repository. ref is a project name or <forge host>/<repo path>; it
// may name a repository that hasn't deployed yet (tokens are created before the first deploy).
func (s *Service) List(ctx context.Context, acc db.Account, ref string) ([]db.DeployToken, error) {
	repo, err := s.repo(ctx, acc, ref, false)
	if err != nil {
		return nil, err
	}
	return s.Store.ListRepoDeployTokens(ctx, db.ListRepoDeployTokensParams{Forge: repo.Forge, ForgeRepoID: repo.ID})
}

// Issue creates a token for a repository and returns it with its secret (shown once). The token
// is bound to the repository's owner as the forge reports it now.
func (s *Service) Issue(ctx context.Context, acc db.Account, ref string, o Options) (db.DeployToken, string, error) {
	repo, err := s.repo(ctx, acc, ref, true)
	if err != nil {
		return db.DeployToken{}, "", err
	}
	now := s.Now()
	var expires *int64
	if o.TTL > 0 {
		expires = store.Ptr(now.Add(o.TTL).Unix())
	}
	allow := int64(0)
	if o.AllowProduction {
		allow = 1
	}
	secret := secretbox.NewToken(Prefix)
	t, err := s.Store.CreateDeployToken(ctx, db.CreateDeployTokenParams{
		TokenHash: secretbox.Hash(secret), Forge: repo.Forge, ForgeRepoID: repo.ID, RepoPath: repo.Path,
		NamespaceID: repo.NamespaceID, NamespacePath: repo.NamespacePath, Description: o.Description,
		AllowProduction: allow, CreatedBy: acc.ID, CreatedAt: now.Unix(), ExpiresAt: expires,
	})
	return t, secret, err
}

// Revoke deletes a token.
func (s *Service) Revoke(ctx context.Context, acc db.Account, id int64) error {
	t, err := s.Store.GetDeployToken(ctx, id)
	if store.IsNotFound(err) {
		return apierr.NotFound("token_not_found", "deploy token %d not found", id)
	}
	if err != nil {
		return err
	}
	if err := s.require(ctx, acc, perms.Repo{Forge: t.Forge, RepoID: t.ForgeRepoID, Path: t.RepoPath}); err != nil {
		return err
	}
	return s.Store.DeleteDeployToken(ctx, id)
}

// require checks admin permission on a repository, recording the repository as observed.
func (s *Service) require(ctx context.Context, acc db.Account, r perms.Repo) error {
	res, err := s.Perms.Require(ctx, acc, r, forge.Admin)
	if res.Observed != nil {
		s.Observer.Observe(ctx, *res.Observed)
	}
	return err
}

// repo resolves ref to a repository and requires admin on it. With live set, the repository is
// read from the forge even when it has a project, so a new token binds to its current owner.
func (s *Service) repo(ctx context.Context, acc db.Account, ref string, live bool) (Repo, error) {
	ref = strings.Trim(ref, "/")
	p, err := projects.Resolve(ctx, s.Store.Queries, ref)
	switch {
	case err == nil && live:
		return s.forgeRepo(ctx, acc, p.Forge, p.ForgeRepoID, p.RepoPath)
	case err == nil:
		if err := s.require(ctx, acc, perms.Repo{Forge: p.Forge, RepoID: p.ForgeRepoID, Path: p.RepoPath}); err != nil {
			return Repo{}, err
		}
		return Repo{Forge: p.Forge, Repo: forge.Repo{ID: p.ForgeRepoID, Path: p.RepoPath, NamespaceID: p.NamespaceID, NamespacePath: p.NamespacePath}}, nil
	case !errors.Is(err, projects.ErrNotFound):
		return Repo{}, err
	}
	host, path, ok := strings.Cut(ref, "/")
	if !ok {
		return Repo{}, apierr.NotFound("project_not_found", "project %q not found", ref).
			WithHint("For a repo that hasn't deployed yet, use <forge host>/<owner>/<repo>.")
	}
	return s.forgeRepo(ctx, acc, strings.ToLower(host), "", path)
}

// forgeRepo reads a repository from the forge, by ID when known, else by path, and requires admin
// on it: server admins, or an identity of the account with admin permission.
func (s *Service) forgeRepo(ctx context.Context, acc db.Account, host, id, path string) (Repo, error) {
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
	look, err := s.Creds.BestRepo(ctx, acc.ID, host, path, func(ctx context.Context, f forge.Forge, token string) (forge.Repo, error) {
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
	if err != nil {
		return Repo{}, err
	}
	enough := look.Found && (look.Repo.Permission >= forge.Admin || serverAdmin)
	if !enough && look.Err != nil {
		return Repo{}, look.Err // an identity we couldn't use might have access
	}
	if !look.Found {
		return Repo{}, apierr.NotFound("repo_not_found", "%s/%s doesn't exist (or you can't see it)", host, path)
	}
	if !enough {
		return Repo{}, apierr.Forbidden("forbidden", "creating deploy tokens needs admin permission on %s/%s", host, look.Repo.Path)
	}
	return Repo{Forge: host, Repo: look.Repo}, nil
}
