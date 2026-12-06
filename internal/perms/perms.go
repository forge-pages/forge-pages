// Package perms authorizes human actions on projects by asking the forge, live, for the caller's
// permission on the repository (spec 2.4, ADR-0002). Results are cached for 60 seconds.
package perms

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/internal/accounts"
	"github.com/forge-pages/forge-pages/internal/apierr"
	"github.com/forge-pages/forge-pages/internal/forge"
	"github.com/forge-pages/forge-pages/internal/store/db"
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

type entry struct {
	perm    forge.Permission
	expires time.Time
}

// Service checks and caches permissions.
type Service struct {
	Accounts *accounts.Service
	Forges   forge.Registry
	Now      func() time.Time

	mu    sync.Mutex
	cache map[key]entry
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Of returns the account's permission on a repo (Admin for server admins).
func (s *Service) Of(ctx context.Context, acc db.Account, r Repo) (forge.Permission, error) {
	if acc.Role == accounts.RoleAdmin {
		return forge.Admin, nil
	}
	return s.forgePermission(ctx, acc, r)
}

func (s *Service) forgePermission(ctx context.Context, acc db.Account, r Repo) (forge.Permission, error) {
	k := key{acc.ID, r.Forge, r.RepoID}
	s.mu.Lock()
	if e, ok := s.cache[k]; ok && s.now().Before(e.expires) {
		s.mu.Unlock()
		return e.perm, nil
	}
	s.mu.Unlock()

	f, ok := s.Forges[r.Forge]
	if !ok {
		return forge.None, apierr.BadRequest("unknown_forge", "forge %q is no longer configured", r.Forge)
	}
	tok, _, err := s.Accounts.ForgeToken(ctx, acc.ID, r.Forge)
	if err != nil {
		if e, ok := apierr.As(err); ok && e.Code == "no_forge_identity" {
			return forge.None, nil
		}
		return forge.None, err
	}
	repo, err := f.RepoByID(ctx, tok, r.RepoID)
	perm := repo.Permission
	switch {
	case errors.Is(err, forge.ErrNotFound):
		perm = forge.None
	case errors.Is(err, forge.ErrUnauthorized):
		return forge.None, apierr.Unauthorized("forge_token_invalid", "%s rejected your stored token", r.Forge).
			WithHint("Log in again with: git pages login --forge %s", r.Forge)
	case err != nil:
		return forge.None, apierr.BadGateway("forge_error", "checking your permission on %s/%s failed: %v", r.Forge, r.Path, err)
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[key]entry{}
	}
	s.cache[k] = entry{perm, s.now().Add(TTL)}
	s.mu.Unlock()
	return perm, nil
}

// Require returns a 403/404 error unless the account has at least `need` on the repo.
func (s *Service) Require(ctx context.Context, acc db.Account, r Repo, need forge.Permission) error {
	p, err := s.Of(ctx, acc, r)
	if err != nil {
		return err
	}
	if p >= need {
		return nil
	}
	if p == forge.None {
		return apierr.NotFound("project_not_found", "project not found (or you can't read %s/%s)", r.Forge, r.Path)
	}
	return apierr.Forbidden("forbidden", "this needs %s permission on %s/%s; you have %s", need, r.Forge, r.Path, p)
}

// Invalidate drops cached entries for an account (e.g. after logout or removal).
func (s *Service) Invalidate(accountID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.cache {
		if k.account == accountID {
			delete(s.cache, k)
		}
	}
}
