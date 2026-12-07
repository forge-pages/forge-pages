// Package perms authorizes human actions on projects by asking the forge, live, for the caller's
// permission on the repository (spec 2.4, ADR-0002). Results are cached for 60 seconds.
package perms

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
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
	// OnRepo, if set, is called with the repository as the forge returned it on each live lookup,
	// so projects follow renames and transfers (spec 2.4).
	OnRepo func(ctx context.Context, forgeHost string, repo forge.Repo)

	mu    sync.Mutex
	cache map[key]entry
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Of returns the account's permission on a repo (Admin for server admins): the most that any of
// its identities on the forge may do. When some identities couldn't be asked (e.g. no stored
// token), err says why, alongside the best permission the others gave.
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
	creds, credErr := s.Accounts.ForgeTokens(ctx, acc.ID, r.Forge)
	if len(creds) == 0 {
		if e, ok := apierr.As(credErr); ok && e.Code == "no_forge_identity" {
			return forge.None, nil
		}
		return forge.None, credErr
	}
	// With several identities on the forge, the account may do what any of them may do.
	perm := forge.None
	var firstErr error
	var seen *forge.Repo
	for _, c := range creds {
		repo, err := f.RepoByID(ctx, c.Token, r.RepoID)
		switch {
		case errors.Is(err, forge.ErrNotFound):
		case errors.Is(err, forge.ErrUnauthorized):
			if firstErr == nil {
				firstErr = apierr.Unauthorized("forge_token_invalid", "%s rejected the stored token for %s", r.Forge, c.User.Username).
					WithHint("Log in again with: git pages login --forge %s", r.Forge)
			}
		case err != nil:
			if firstErr == nil {
				firstErr = apierr.BadGateway("forge_error", "checking your permission on %s/%s failed: %v", r.Forge, r.Path, err)
			}
		default:
			perm = max(perm, repo.Permission)
			if seen == nil {
				seen = &repo
			}
		}
	}
	if seen != nil && s.OnRepo != nil {
		s.OnRepo(ctx, r.Forge, *seen)
	}
	if firstErr == nil {
		firstErr = credErr
	}
	if firstErr != nil {
		return perm, firstErr // incomplete: not cached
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
	if p >= need {
		return nil
	}
	if err != nil {
		return err // an identity we couldn't ask might have had enough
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
