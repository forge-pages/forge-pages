// Package accounts manages accounts, forge identities, invites, sessions and the human login flows
// (OAuth device flow, or browser + PKCE), and keeps the encrypted forge OAuth tokens fresh.
package accounts

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Token prefixes.
const (
	SessionPrefix = "fps_"
	InvitePrefix  = "fpi_"
)

// Roles.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// NamespaceEnabler auto-enables personal namespaces on login (implemented by the namespaces service).
type NamespaceEnabler interface {
	EnablePersonal(ctx context.Context, f forge.Forge, token string, u forge.User, identityID, accountID int64) error
}

// Service implements accounts and login.
type Service struct {
	Store      *store.Store
	Forges     forge.Registry
	Box        *secretbox.Box
	Cfg        *config.Server
	Namespaces NamespaceEnabler
	Log        *slog.Logger
	Now        func() time.Time
	// HTTPClient is used for OAuth token exchanges.
	HTTPClient *http.Client

	loginStartMu     sync.Mutex
	loginStartSecond int64
	loginStarts      int
}

func (s *Service) oauthCtx(ctx context.Context) context.Context {
	if s.HTTPClient != nil {
		return context.WithValue(ctx, oauth2.HTTPClient, s.HTTPClient)
	}
	return ctx
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// CallbackURL is the OAuth redirect URI for a forge.
func (s *Service) CallbackURL(forgeHost string) string {
	return s.Cfg.PublicURL + "/auth/" + forgeHost + "/callback"
}

func (s *Service) forge(host string) (forge.Forge, error) {
	f, ok := s.Forges[strings.ToLower(host)]
	if !ok {
		return nil, apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host).
			WithHint("Configured forges: %s", strings.Join(s.forgeHosts(), ", "))
	}
	if !f.Config().LoginEnabled() {
		return nil, apierr.BadRequest("login_disabled", "login with %s is not configured on this server (no OAuth app)", host)
	}
	return f, nil
}

func (s *Service) forgeHosts() []string {
	var hosts []string
	for _, f := range s.Cfg.Forges {
		hosts = append(hosts, f.Host)
	}
	return hosts
}

// ---- sessions ----

// Authenticate resolves a session token.
func (s *Service) Authenticate(ctx context.Context, token string) (db.Account, db.Session, error) {
	sess, err := s.Store.GetSessionByHash(ctx, secretbox.Hash(token))
	if err != nil || sess.ExpiresAt < s.now().Unix() {
		if err != nil && !store.IsNotFound(err) {
			return db.Account{}, db.Session{}, err
		}
		return db.Account{}, db.Session{}, apierr.Unauthorized("session_invalid", "your session is invalid or expired").
			WithHint("Log in again with: git pages login")
	}
	acc, err := s.Store.GetAccount(ctx, sess.AccountID)
	if err != nil {
		return db.Account{}, db.Session{}, err
	}
	if now := s.now().Unix(); now-sess.LastUsedAt > 60 {
		_ = s.Store.TouchSession(ctx, db.TouchSessionParams{LastUsedAt: now, ID: sess.ID})
	}
	return acc, sess, nil
}

func (s *Service) createSession(ctx context.Context, q *db.Queries, accountID int64) (string, error) {
	tok := secretbox.NewToken(SessionPrefix)
	now := s.now()
	_, err := q.CreateSession(ctx, db.CreateSessionParams{
		TokenHash: secretbox.Hash(tok), AccountID: accountID,
		CreatedAt: now.Unix(), ExpiresAt: now.Add(s.Cfg.Sessions.TTL.D()).Unix(), LastUsedAt: now.Unix(),
	})
	return tok, err
}

// Logout revokes a session. Forge tokens are discarded when the account has no sessions left.
func (s *Service) Logout(ctx context.Context, sess db.Session) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteSession(ctx, sess.ID); err != nil {
			return err
		}
		n, err := q.CountAccountSessions(ctx, sess.AccountID)
		if err != nil {
			return err
		}
		if n == 0 {
			return q.ClearAccountForgeTokens(ctx, sess.AccountID)
		}
		return nil
	})
}

// ---- forge tokens ----

// Cred is a usable forge token of one linked identity.
type Cred struct {
	Token      string
	User       forge.User
	IdentityID int64
}

// ForgeTokens returns a valid OAuth token for every identity the account has linked on a forge,
// most recently used first, refreshing (and persisting) them as needed. An account may link several
// users of the same forge; callers combine what each of them may do.
//
// Identities whose token is missing or can't be refreshed are skipped, and err reports the first
// such problem, so err may be set alongside usable creds: callers use it as the explanation when
// the remaining identities aren't enough. With no creds, err is always set (no_forge_identity when
// nothing is linked on the forge).
func (s *Service) ForgeTokens(ctx context.Context, accountID int64, forgeHost string) (creds []Cred, err error) {
	idents, err := s.Store.ListAccountForgeIdentities(ctx, db.ListAccountForgeIdentitiesParams{AccountID: accountID, Forge: forgeHost})
	if err != nil {
		return nil, err
	}
	if len(idents) == 0 {
		return nil, apierr.Forbidden("no_forge_identity", "your account has no linked identity on %s", forgeHost).
			WithHint("Link one with: git pages link --forge %s", forgeHost)
	}
	var first error
	for _, ident := range idents {
		c, err := s.IdentityToken(ctx, ident)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		creds = append(creds, c)
	}
	return creds, first
}

// IdentityToken returns a valid token for one identity, refreshing (and persisting) it if needed.
func (s *Service) IdentityToken(ctx context.Context, ident db.ForgeIdentity) (Cred, error) {
	forgeHost := ident.Forge
	user := forge.User{ID: ident.ForgeUserID, Username: ident.Username}
	who := forgeHost + "/" + ident.Username
	access, err := s.Box.Open(ident.AccessToken)
	if err != nil {
		return Cred{}, err
	}
	if access == "" {
		return Cred{}, apierr.Unauthorized("forge_token_missing", "no stored token for %s", who).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	tok := &oauth2.Token{AccessToken: access}
	if ident.TokenExpiry != nil {
		tok.Expiry = time.Unix(*ident.TokenExpiry, 0)
	}
	if tok.Expiry.IsZero() || tok.Expiry.After(s.now().Add(time.Minute)) {
		return Cred{Token: access, User: user, IdentityID: ident.ID}, nil
	}
	refresh, err := s.Box.Open(ident.RefreshToken)
	if err != nil || refresh == "" {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "the token for %s expired", who).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	f, ok := s.Forges[forgeHost]
	if !ok {
		return Cred{}, apierr.BadRequest("unknown_forge", "forge %q is no longer configured", forgeHost)
	}
	tok.RefreshToken = refresh
	tok.Expiry = s.now().Add(-time.Second) // force refresh
	newTok, err := f.OAuthConfig(s.CallbackURL(forgeHost)).TokenSource(s.oauthCtx(ctx), tok).Token()
	if err != nil {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "refreshing the token for %s failed: %v", who, err).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	if err := s.Store.UpdateIdentityTokens(ctx, s.tokenParams(ident.ID, newTok)); err != nil {
		return Cred{}, err
	}
	return Cred{Token: newTok.AccessToken, User: user, IdentityID: ident.ID}, nil
}

func (s *Service) tokenParams(identID int64, t *oauth2.Token) db.UpdateIdentityTokensParams {
	p := db.UpdateIdentityTokensParams{
		AccessToken: s.Box.Seal(t.AccessToken), RefreshToken: s.Box.Seal(t.RefreshToken),
		UpdatedAt: s.now().Unix(), ID: identID,
	}
	if !t.Expiry.IsZero() {
		p.TokenExpiry = store.Ptr(t.Expiry.Unix())
	}
	return p
}

// ---- invites ----

// CreateInvite creates an invite and returns its code (shown once).
func (s *Service) CreateInvite(ctx context.Context, by db.Account, role string, ttl time.Duration) (db.Invite, string, error) {
	if role != RoleAdmin && role != RoleMember {
		return db.Invite{}, "", apierr.BadRequest("invalid_role", "role must be admin or member")
	}
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	code := secretbox.NewToken(InvitePrefix)
	now := s.now()
	inv, err := s.Store.CreateInvite(ctx, db.CreateInviteParams{
		CodeHash: secretbox.Hash(code), Role: role, CreatedBy: &by.ID,
		CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(),
	})
	return inv, code, err
}

// RevokeInvite deletes an invite.
func (s *Service) RevokeInvite(ctx context.Context, id int64) error {
	n, err := s.Store.DeleteInvite(ctx, id)
	if err == nil && n == 0 {
		return apierr.NotFound("invite_not_found", "invite %d not found", id)
	}
	return err
}

// ---- users ----

// SetRole promotes or demotes an account. The last admin can't be demoted.
func (s *Service) SetRole(ctx context.Context, id int64, role string) (db.Account, error) {
	if role != RoleAdmin && role != RoleMember {
		return db.Account{}, apierr.BadRequest("invalid_role", "role must be admin or member")
	}
	var acc db.Account
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if acc, err = q.GetAccount(ctx, id); err != nil {
			if store.IsNotFound(err) {
				return apierr.NotFound("user_not_found", "account %d not found", id)
			}
			return err
		}
		if acc.Role == RoleAdmin && role == RoleMember {
			if n, err := q.CountAdmins(ctx); err != nil {
				return err
			} else if n <= 1 {
				return apierr.Conflict("last_admin", "the last admin can't be demoted").WithHint("Promote another account first.")
			}
		}
		acc.Role = role
		return q.SetAccountRole(ctx, db.SetAccountRoleParams{Role: role, ID: id})
	})
	return acc, err
}

// MaxNameLength is the longest account name, in characters.
const MaxNameLength = 64

// CleanName trims an account name and checks it.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", apierr.BadRequest("invalid_name", "the name can't be empty")
	case utf8.RuneCountInString(name) > MaxNameLength:
		return "", apierr.BadRequest("invalid_name", "the name is longer than %d characters", MaxNameLength)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "", apierr.BadRequest("invalid_name", "the name contains control characters")
	}
	return name, nil
}

// SetName renames an account. Names are display names: they needn't be unique, and logins never
// overwrite them (a new account starts with its forge username).
func (s *Service) SetName(ctx context.Context, id int64, name string) (db.Account, error) {
	name, err := CleanName(name)
	if err != nil {
		return db.Account{}, err
	}
	var acc db.Account
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if acc, err = q.GetAccount(ctx, id); err != nil {
			if store.IsNotFound(err) {
				return apierr.NotFound("user_not_found", "account %d not found", id)
			}
			return err
		}
		acc.Name = name
		return q.SetAccountName(ctx, db.SetAccountNameParams{Name: name, ID: id})
	})
	return acc, err
}

// Remove deletes an account: identities, sessions, namespace memberships and the deploy tokens it
// created go with it (foreign-key cascades). Its identities' personal namespaces are disabled; orgs
// stay enabled, orphaned if it was their last member (ADR-0009).
func (s *Service) Remove(ctx context.Context, id int64) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		acc, err := q.GetAccount(ctx, id)
		if store.IsNotFound(err) {
			return apierr.NotFound("user_not_found", "account %d not found", id)
		}
		if err != nil {
			return err
		}
		if acc.Role == RoleAdmin {
			if n, err := q.CountAdmins(ctx); err != nil {
				return err
			} else if n <= 1 {
				return apierr.Conflict("last_admin", "the last admin can't be removed")
			}
		}
		if err := q.DeleteAccount(ctx, id); err != nil {
			return err
		}
		return s.disableMemberlessPersonal(ctx, q)
	})
}

// disableMemberlessPersonal disables personal namespaces whose identity is gone.
func (s *Service) disableMemberlessPersonal(ctx context.Context, q *db.Queries) error {
	n, err := q.DeleteMemberlessPersonalNamespaces(ctx)
	if n > 0 {
		s.Log.Info("personal namespaces disabled: their identity was unlinked", "count", n)
	}
	return err
}

// Unlink removes one of the account's own forge identities. The last one can't go: without it,
// nobody could log in to the account. The identity's memberships end and its personal namespace is
// disabled; an org it was the last member of is orphaned (ADR-0009).
func (s *Service) Unlink(ctx context.Context, accountID, identityID int64) (db.ForgeIdentity, error) {
	var ident db.ForgeIdentity
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		var err error
		ident, err = q.GetIdentityByID(ctx, identityID)
		if store.IsNotFound(err) || (err == nil && ident.AccountID != accountID) {
			return apierr.NotFound("identity_not_found", "you have no linked identity %d", identityID).
				WithHint("List yours with: git pages whoami")
		}
		if err != nil {
			return err
		}
		n, err := q.CountAccountIdentities(ctx, accountID)
		if err != nil {
			return err
		}
		if n <= 1 {
			return apierr.Conflict("last_identity", "%s/%s is your only linked identity; without it you couldn't log in", ident.Forge, ident.Username).
				WithHint("Link another one first with: git pages link")
		}
		if _, err := q.DeleteAccountIdentity(ctx, db.DeleteAccountIdentityParams{ID: identityID, AccountID: accountID}); err != nil {
			return err
		}
		return s.disableMemberlessPersonal(ctx, q)
	})
	if err == nil {
		s.Log.Info("identity unlinked", "account", accountID, "forge", ident.Forge, "user", ident.Username)
	}
	return ident, err
}

// IsUnclaimed reports whether the server has no accounts yet.
func (s *Service) IsUnclaimed(ctx context.Context) (bool, error) {
	n, err := s.Store.CountAccounts(ctx)
	return n == 0, err
}

// WarnIfUnclaimed logs the bootstrap warning (spec 2.1).
func (s *Service) WarnIfUnclaimed(ctx context.Context) {
	if ok, err := s.IsUnclaimed(ctx); err == nil && ok {
		s.Log.Warn("server is unclaimed: the next login becomes admin",
			"hint", fmt.Sprintf("run `git pages login --server %s` now", s.Cfg.PublicURL))
	}
}
