// Package perms authorizes human actions on projects by asking the forge, live, for the caller's
// permission on the repository (spec 2.4, ADR-0002). Results are cached for 60 seconds.
package perms

import (
	"context"
	"errors"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

// TTL of cached permission lookups.
const TTL = 60 * time.Second

// Repo identifies a repository on a forge.
type Repo struct {
	Forge  string
	RepoID string
	Path   string // for messages
}

type key struct {
	account int64
	forge   string
	repo    string
}

// Service checks and caches permissions.
type Service struct {
	Creds *creds.Service
	cache *ttlcache.Cache[key, forge.Permission]
}

// New returns a permission service; now is the clock of the cache.
func New(c *creds.Service, now func() time.Time) *Service {
	return &Service{Creds: c, cache: ttlcache.New[key, forge.Permission](TTL, now)}
}

// Result is an account's permission on a repository.
type Result struct {
	Permission forge.Permission
	// Observed is the repository as the forge just returned it, when it was asked (not for cached
	// results or server admins). Callers record it on the project, so projects follow renames and
	// transfers (spec 2.4).
	Observed *projects.RepoRef
}

// Of returns the account's permission on a repo (Admin for server admins): the most that any of
// its identities on the forge may do. When some identities couldn't be asked (e.g. no stored
// token), err says why, alongside the best permission the others gave.
func (s *Service) Of(ctx context.Context, acc db.Account, r Repo) (Result, error) {
	if acc.Role == accounts.RoleAdmin {
		return Result{Permission: forge.Admin}, nil
	}
	k := key{acc.ID, r.Forge, r.RepoID}
	if p, ok := s.cache.Get(k); ok {
		return Result{Permission: p}, nil
	}
	look, err := s.Creds.BestRepo(ctx, acc.ID, r.Forge, r.Path, func(ctx context.Context, f forge.Forge, token string) (forge.Repo, error) {
		return f.RepoByID(ctx, token, r.RepoID)
	})
	if errors.Is(err, creds.ErrNoForgeIdentity) {
		return Result{Permission: forge.None}, nil
	}
	if err != nil {
		return Result{Permission: forge.None}, err
	}
	res := Result{Permission: forge.None}
	if look.Found {
		res.Permission = look.Repo.Permission
		res.Observed = &projects.RepoRef{
			Forge: r.Forge, RepoID: look.Repo.ID, RepoPath: look.Repo.Path,
			NamespaceID: look.Repo.NamespaceID, NamespacePath: look.Repo.NamespacePath,
		}
	}
	if look.Err != nil {
		return res, look.Err // incomplete: not cached
	}
	s.cache.Set(k, res.Permission)
	return res, nil
}

// Require returns a 403/404 error unless the account has at least `need` on the repo.
func (s *Service) Require(ctx context.Context, acc db.Account, r Repo, need forge.Permission) (Result, error) {
	res, err := s.Of(ctx, acc, r)
	if res.Permission >= need {
		return res, nil
	}
	if err != nil {
		return res, err // an identity we couldn't ask might have had enough
	}
	if res.Permission == forge.None {
		return res, apierr.NotFound("project_not_found", "project not found (or you can't read %s/%s)", r.Forge, r.Path)
	}
	return res, apierr.Forbidden("forbidden", "this needs %s permission on %s/%s; you have %s", need, r.Forge, r.Path, res.Permission)
}

// Invalidate drops cached entries for an account (e.g. after logout, unlinking or removal).
func (s *Service) Invalidate(accountID int64) {
	s.cache.DeleteFunc(func(k key) bool { return k.account == accountID })
}
