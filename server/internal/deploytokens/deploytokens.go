// Package deploytokens issues, lists and revokes project tokens (formerly deploy tokens):
// long-lived secrets bound to one repository with immutable read and deploy scopes, optionally
// restricted to one pull/merge request (spec 3.2, 11.5, ADR-0012). Managing them needs admin
// permission on the repository.
package deploytokens

import (
	"context"
	"log/slog"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/perms"
	"github.com/forge-pages/forge-pages/server/internal/repoaccess"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tokenscope"
)

// Prefix marks project tokens.
const Prefix = "fp_"

// Service manages project tokens.
type Service struct {
	Store *store.Store
	Repos *repoaccess.Service
	Log   *slog.Logger
	Now   func() time.Time
}

// action is what managing tokens is called in permission errors.
const action = "creating project tokens"

// Options of a new token.
type Options struct {
	Scopes      []string // empty: apitypes.DefaultTokenScopes
	Preview     int64    // restricts the token to one PR; 0: none
	TTL         time.Duration
	Description string
}

// List returns the tokens of a repository. ref is a project name or <forge host>/<repo path>; it
// may name a repository that hasn't deployed yet (tokens are created before the first deploy).
func (s *Service) List(ctx context.Context, acc db.Account, ref string) ([]db.DeployToken, error) {
	repo, err := s.Repos.Admin(ctx, acc, ref, action, false)
	if err != nil {
		return nil, err
	}
	return s.Store.ListRepoDeployTokens(ctx, db.ListRepoDeployTokensParams{Forge: repo.Forge, ForgeRepoID: repo.ID})
}

// Issue creates a token for a repository and returns it with its secret (shown once). The token
// is bound to the repository's owner as the forge reports it now.
func (s *Service) Issue(ctx context.Context, acc db.Account, ref string, o Options) (db.DeployToken, string, error) {
	scopes, err := tokenscope.Normalize(o.Scopes, o.Preview)
	if err != nil {
		return db.DeployToken{}, "", err
	}
	repo, err := s.Repos.Admin(ctx, acc, ref, action, true)
	if err != nil {
		return db.DeployToken{}, "", err
	}
	now := s.Now()
	var expires *int64
	if o.TTL > 0 {
		expires = store.Ptr(now.Add(o.TTL).Unix())
	}
	var preview *int64
	if o.Preview > 0 {
		preview = &o.Preview
	}
	secret := secretbox.NewToken(Prefix)
	t, err := s.Store.CreateDeployToken(ctx, db.CreateDeployTokenParams{
		TokenHash: secretbox.Hash(secret), Forge: repo.Forge, ForgeRepoID: repo.ID, RepoPath: repo.Path,
		NamespaceID: repo.NamespaceID, NamespacePath: repo.NamespacePath, Description: o.Description,
		Scopes: tokenscope.Encode(scopes), PreviewNumber: preview, CreatedBy: acc.ID, CreatedAt: now.Unix(), ExpiresAt: expires,
	})
	if err == nil && s.Log != nil {
		s.Log.Info("project token created", "token", t.ID, "repo", repo.Forge+"/"+repo.Path, "scopes", t.Scopes,
			"preview", o.Preview, "expires", expires != nil, "by", acc.ID)
	}
	return t, secret, err
}

// Revoke deletes a token.
func (s *Service) Revoke(ctx context.Context, acc db.Account, id int64) error {
	t, err := s.Store.GetDeployToken(ctx, id)
	if store.IsNotFound(err) {
		return apierr.NotFound("token_not_found", "project token %d not found", id)
	}
	if err != nil {
		return err
	}
	if err := s.Repos.Require(ctx, acc, perms.Repo{Forge: t.Forge, RepoID: t.ForgeRepoID, Path: t.RepoPath}); err != nil {
		return err
	}
	if err := s.Store.DeleteDeployToken(ctx, id); err != nil {
		return err
	}
	if s.Log != nil {
		s.Log.Info("project token revoked", "token", id, "repo", t.Forge+"/"+t.RepoPath, "by", acc.ID)
	}
	return nil
}
