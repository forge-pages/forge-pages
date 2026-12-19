// Package auth resolves the bearer token of an API request: a session token (humans),
// a CI identity token (OIDC JWT) or a project token.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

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
	Creds    *creds.Service
	Forges   forge.Registry
	Verifier *oidc.Verifier
	Store    *store.Store
	Now      func() time.Time

	ownersOnce sync.Once
	owners     *ttlcache.Cache[ownerKey, db.DeployToken] // verified repository owners of project tokens
}

// ownerTTL is how long a verified owner of a project token's repository is reused for site reads.
const ownerTTL = 60 * time.Second

// touchInterval limits how often a token's last use is written.
const touchInterval = 60

type ownerKey struct {
	id   int64
	hash string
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
	case strings.HasPrefix(tok, accounts.SessionPrefix):
		acc, sess, err := a.Accounts.Authenticate(ctx, tok)
		if err != nil {
			return nil, err
		}
		return &Principal{Account: &acc, Session: &sess}, nil
	case strings.HasPrefix(tok, deploytokens.Prefix):
		t, err := a.Store.GetDeployTokenByHash(ctx, secretbox.Hash(tok))
		if store.IsNotFound(err) || (err == nil && t.ExpiresAt != nil && *t.ExpiresAt < a.Now().Unix()) {
			return nil, apierr.Unauthorized("invalid_token", "project token is invalid, revoked or expired")
		}
		if err != nil {
			return nil, err
		}
		if err := a.refreshDeployRepo(ctx, &t); err != nil {
			return nil, err
		}
		a.touch(ctx, t.ID)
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

func (a *Authenticator) touch(ctx context.Context, id int64) {
	now := a.Now().Unix()
	_ = a.Store.TouchDeployToken(ctx, db.TouchDeployTokenParams{Now: now, ID: id, Before: now - touchInterval})
}

// ProjectToken authenticates a project token presented to a protected site (spec 11.5): it must
// exist, be unexpired and still belong to its repository's current owner. Expiry and revocation are
// checked on every use; the owner check is reused for up to a minute. Errors are 401 for an invalid
// token, 403 for an unverifiable owner and 503 when the forge can't be asked.
func (a *Authenticator) ProjectToken(ctx context.Context, secret string) (*db.DeployToken, error) {
	invalid := apierr.Unauthorized("invalid_token", "project token is invalid, revoked or expired")
	if !strings.HasPrefix(secret, deploytokens.Prefix) || len(secret) > 128 {
		return nil, invalid
	}
	t, err := a.Store.GetDeployTokenByHash(ctx, secretbox.Hash(secret))
	if store.IsNotFound(err) || (err == nil && t.ExpiresAt != nil && *t.ExpiresAt < a.Now().Unix()) {
		return nil, invalid
	}
	if err != nil {
		return nil, err
	}
	a.ownersOnce.Do(func() { a.owners = ttlcache.New[ownerKey, db.DeployToken](ownerTTL, a.Now) })
	key := ownerKey{t.ID, t.TokenHash}
	if cached, ok := a.owners.Get(key); ok && cached.NamespaceID == t.NamespaceID {
		t.RepoPath, t.NamespacePath = cached.RepoPath, cached.NamespacePath
	} else {
		if err := a.refreshDeployRepo(ctx, &t); err != nil {
			return nil, err
		}
		a.owners.Set(key, t)
	}
	a.touch(ctx, t.ID)
	return &t, nil
}

// refreshDeployRepo checks the token's original owner against the forge, even if nobody
// has viewed the project since a transfer. Private repos require the creator's linked OAuth access.
func (a *Authenticator) refreshDeployRepo(ctx context.Context, t *db.DeployToken) error {
	f, ok := a.Forges[t.Forge]
	if !ok {
		return apierr.Forbidden("deploy_repo_unverified", "forge %s is no longer configured", t.Forge)
	}
	r, err := f.RepoByID(ctx, "", t.ForgeRepoID)
	unavailable := err != nil && !errors.Is(err, forge.ErrNotFound) && !errors.Is(err, forge.ErrUnauthorized)
	if err != nil {
		creds, _ := a.Creds.ForgeTokens(ctx, t.CreatedBy, t.Forge)
		for _, c := range creds {
			r, err = f.RepoByID(ctx, c.Token, t.ForgeRepoID)
			if err == nil {
				break
			}
			unavailable = unavailable || !errors.Is(err, forge.ErrNotFound) && !errors.Is(err, forge.ErrUnauthorized)
		}
	}
	if err != nil && unavailable {
		return &apierr.Error{
			Status: http.StatusServiceUnavailable, Code: "forge_unavailable",
			Message: fmt.Sprintf("could not reach %s to verify the owner of %s", t.Forge, t.RepoPath),
		}
	}
	if err != nil || r.ID != t.ForgeRepoID || r.NamespaceID == "" {
		return apierr.Forbidden("deploy_repo_unverified", "could not verify the current owner of %s/%s", t.Forge, t.RepoPath).
			WithHint("For private repositories, the token creator needs a usable linked forge login with repository access.")
	}
	if r.NamespaceID != t.NamespaceID {
		return apierr.Forbidden("deploy_repo_transferred", "the repository changed owners after this project token was issued").
			WithHint("Create a new project token under the repository's current owner.")
	}
	t.RepoPath, t.NamespacePath = r.Path, r.NamespacePath
	return nil
}

// resolveRepo fills the repository and owner IDs of a CI identity whose token carries only paths
// (Forgejo 15), by looking the repository up on the forge. The lookup is anonymous, so it works for
// public repositories; private ones need a project token until the forge puts IDs into its tokens.
func (a *Authenticator) resolveRepo(ctx context.Context, id *oidc.Identity) error {
	f, ok := a.Forges[id.Forge]
	if !ok {
		return apierr.Unauthorized("invalid_token", "forge %s is not configured", id.Forge)
	}
	r, err := f.RepoByPath(ctx, "", id.RepoPath)
	switch {
	case errors.Is(err, forge.ErrNotFound) || errors.Is(err, forge.ErrUnauthorized):
		return apierr.Unauthorized("invalid_token", "the CI token of %s/%s carries no repository ID, and the repository isn't publicly readable to look it up", id.Forge, id.RepoPath).
			WithHint("Use a project token for private repositories on this forge version: git pages token create %s/%s", id.Forge, id.RepoPath)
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
