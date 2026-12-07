// Package auth resolves the bearer token of an API request: a session token (humans),
// a CI identity token (OIDC JWT) or a deploy token.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// DeployTokenPrefix marks deploy tokens.
const DeployTokenPrefix = "fp_"

// Principal is an authenticated caller.
type Principal struct {
	Account *db.Account
	Session *db.Session
	CI      *oidc.Identity
	Token   *db.DeployToken
}

// IsHuman reports whether the caller is a logged-in account.
func (p *Principal) IsHuman() bool { return p != nil && p.Account != nil }

// Authenticator dispatches bearer tokens.
type Authenticator struct {
	Accounts *accounts.Service
	Forges   forge.Registry
	Verifier *oidc.Verifier
	Store    *store.Store
	Now      func() time.Time
}

func (a *Authenticator) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Bearer extracts the bearer token from a request.
func Bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// Authenticate resolves the request's bearer token. It returns (nil, nil) when there is none.
func (a *Authenticator) Authenticate(ctx context.Context, r *http.Request) (*Principal, error) {
	tok := Bearer(r)
	switch {
	case tok == "":
		return nil, nil
	case strings.HasPrefix(tok, accounts.SessionPrefix), strings.HasPrefix(tok, "gps_"):
		acc, sess, err := a.Accounts.Authenticate(ctx, tok)
		if err != nil {
			return nil, err
		}
		return &Principal{Account: &acc, Session: &sess}, nil
	case strings.HasPrefix(tok, DeployTokenPrefix), strings.HasPrefix(tok, "gp_"):
		t, err := a.Store.GetDeployTokenByHash(ctx, secretbox.Hash(tok))
		if store.IsNotFound(err) || (err == nil && t.ExpiresAt != nil && *t.ExpiresAt < a.now().Unix()) {
			return nil, apierr.Unauthorized("invalid_token", "deploy token is invalid, revoked or expired")
		}
		if err != nil {
			return nil, err
		}
		if err := a.refreshDeployRepo(ctx, &t); err != nil {
			return nil, err
		}
		_ = a.Store.TouchDeployToken(ctx, db.TouchDeployTokenParams{LastUsedAt: store.Ptr(a.now().Unix()), ID: t.ID})
		return &Principal{Token: &t}, nil
	case oidc.LooksLikeJWT(tok):
		id, err := a.Verifier.Verify(ctx, tok)
		if err != nil {
			var e *oidc.Error
			if errors.As(err, &e) {
				return nil, apierr.Unauthorized("invalid_token", "%s", e.Msg)
			}
			return nil, err
		}
		if id.ResolveByPath {
			if err := a.resolveRepo(ctx, id); err != nil {
				return nil, err
			}
		}
		return &Principal{CI: id}, nil
	}
	return nil, apierr.Unauthorized("invalid_token", "unrecognised bearer token")
}

// refreshDeployRepo checks the token's original owner against the forge, even if nobody
// has viewed the project since a transfer. Private repos require the creator's linked OAuth access.
func (a *Authenticator) refreshDeployRepo(ctx context.Context, t *db.DeployToken) error {
	f, ok := a.Forges[t.Forge]
	if !ok {
		return apierr.Forbidden("deploy_repo_unverified", "forge %s is no longer configured", t.Forge)
	}
	r, err := f.RepoByID(ctx, "", t.ForgeRepoID)
	if err != nil {
		creds, _ := a.Accounts.ForgeTokens(ctx, t.CreatedBy, t.Forge)
		for _, c := range creds {
			r, err = f.RepoByID(ctx, c.Token, t.ForgeRepoID)
			if err == nil {
				break
			}
		}
	}
	if err != nil || r.ID != t.ForgeRepoID || r.NamespaceID == "" {
		return apierr.Forbidden("deploy_repo_unverified", "could not verify the current owner of %s/%s", t.Forge, t.RepoPath).
			WithHint("For private repositories, the token creator needs a usable linked forge login with repository access.")
	}
	if r.NamespaceID != t.NamespaceID {
		return apierr.Forbidden("deploy_repo_transferred", "the repository changed owners after this deploy token was issued").
			WithHint("Create a new deploy token under the repository's current owner.")
	}
	t.RepoPath, t.NamespacePath = r.Path, r.NamespacePath
	return nil
}

// resolveRepo fills the repository and owner IDs of a CI identity whose token carries only paths
// (Forgejo 15), by looking the repository up on the forge. The lookup is anonymous, so it works for
// public repositories; private ones need a deploy token until the forge puts IDs into its tokens.
func (a *Authenticator) resolveRepo(ctx context.Context, id *oidc.Identity) error {
	f, ok := a.Forges[id.Forge]
	if !ok {
		return apierr.Unauthorized("invalid_token", "forge %s is not configured", id.Forge)
	}
	r, err := f.RepoByPath(ctx, "", id.RepoPath)
	switch {
	case errors.Is(err, forge.ErrNotFound) || errors.Is(err, forge.ErrUnauthorized):
		return apierr.Unauthorized("invalid_token", "the CI token of %s/%s carries no repository ID, and the repository isn't publicly readable to look it up", id.Forge, id.RepoPath).
			WithHint("Use a deploy token for private repositories on this forge version: git pages token create %s/%s", id.Forge, id.RepoPath)
	case err != nil:
		return apierr.BadGateway("forge_error", "looking up %s/%s failed: %v", id.Forge, id.RepoPath, err)
	case !strings.EqualFold(r.Path, id.RepoPath):
		return apierr.Unauthorized("invalid_token", "repository %s/%s resolves to %s", id.Forge, id.RepoPath, r.Path)
	}
	if id.RepoID != "" && id.RepoID != r.ID {
		return apierr.Unauthorized("invalid_token", "the token's repository ID doesn't match %s/%s", id.Forge, id.RepoPath)
	}
	id.RepoID, id.NamespaceID, id.NamespacePath = r.ID, r.NamespaceID, r.NamespacePath
	id.ResolveByPath = false
	return nil
}
