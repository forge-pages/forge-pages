// Package accounts manages accounts, forge identities, invites, sessions and the human login flows
// (OAuth device flow, or browser + PKCE). The creds package keeps the stored forge tokens fresh.
package accounts

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Token prefixes.
const (
	SessionPrefix        = "fps_" // CLI sessions, sent as a bearer token
	BrowserSessionPrefix = "fpw_" // dashboard sessions, sent only as a cookie
	InvitePrefix         = "fpi_"
)

// Roles.
const (
	RoleAdmin  = apitypes.RoleAdmin
	RoleMember = apitypes.RoleMember
)

// DefaultInviteTTL is how long an invite stays valid unless its creator chooses otherwise.
const DefaultInviteTTL = 7 * 24 * time.Hour

// NamespaceEnabler auto-enables personal namespaces on login (implemented by the namespaces service).
type NamespaceEnabler interface {
	EnablePersonal(ctx context.Context, f forge.Forge, token string, u forge.User, identityID, accountID int64) error
}

// Service implements accounts and login.
type Service struct {
	Store      *store.Store
	Creds      *creds.Service
	Box        *secretbox.Box // seals OAuth tokens of pending browser logins
	Cfg        *config.Server
	Namespaces NamespaceEnabler
	// OnChange is called after an account's sessions or identities changed (logout, link, unlink,
	// removal), e.g. to drop cached permissions.
	OnChange func(accountID int64)
	Log      *slog.Logger
	Now      func() time.Time
	// HTTPClient is used for OAuth requests the oauth2 package doesn't make (device polling).
	HTTPClient *http.Client

	// Starts limits the logins one client IP starts, so a single client can't use up what all of them
	// share: the starts per second below and the pending logins.
	Starts *throttle.Limiter
	// CLI logins and dashboard logins have their own start limits, so a flood of one can't
	// block the other.
	cliStarts, browserStarts startLimiter
}

func (s *Service) changed(accountID int64) {
	if s.OnChange != nil {
		s.OnChange(accountID)
	}
}

// loginForge returns a forge that has login configured.
func (s *Service) loginForge(host string) (forge.Forge, error) {
	f, err := s.Creds.Forge(host)
	if err != nil {
		return nil, err
	}
	if !f.Config().LoginEnabled() {
		return nil, apierr.BadRequest("login_disabled", "login with %s is not configured on this server (no OAuth app)", host)
	}
	return f, nil
}

// ---- sessions ----

// Authenticate resolves a session token. userAgent keeps the session's client name current, as browsers
// and the CLI are updated while a session lasts.
func (s *Service) Authenticate(ctx context.Context, token, userAgent string) (db.Account, db.Session, error) {
	sess, err := s.Store.GetSessionByHash(ctx, secretbox.Hash(token))
	if err != nil || sess.ExpiresAt <= s.Now().Unix() {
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
	name := cmp.Or(clientName(sess.Client, userAgent), sess.ClientName)
	if now := s.Now().Unix(); now-sess.LastUsedAt > 60 || name != sess.ClientName {
		_ = s.Store.TouchSession(ctx, db.TouchSessionParams{LastUsedAt: now, ClientName: name, ID: sess.ID})
	}
	return acc, sess, nil
}

// createSession starts a session of a client kind (ClientCLI or ClientBrowser) and returns its token.
func (s *Service) createSession(ctx context.Context, q *db.Queries, accountID int64, client, userAgent string) (string, error) {
	prefix := SessionPrefix
	if client == ClientBrowser {
		prefix = BrowserSessionPrefix
	}
	tok := secretbox.NewToken(prefix)
	now := s.Now()
	_, err := q.CreateSession(ctx, db.CreateSessionParams{
		Client: client, ClientName: clientName(client, userAgent), TokenHash: secretbox.Hash(tok), AccountID: accountID,
		CreatedAt: now.Unix(), ExpiresAt: now.Add(s.Cfg.Sessions.TTL.D()).Unix(), LastUsedAt: now.Unix(),
	})
	return tok, err
}

// Logout revokes a session. Forge tokens are discarded when the account has no sessions left.
func (s *Service) Logout(ctx context.Context, sess db.Session) error {
	defer s.changed(sess.AccountID)
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteSession(ctx, sess.TokenHash); err != nil {
			return err
		}
		return s.dropUnusedForgeTokens(ctx, q, sess.AccountID)
	})
}

// dropUnusedForgeTokens discards an account's forge tokens once it has no session left.
func (s *Service) dropUnusedForgeTokens(ctx context.Context, q *db.Queries, account int64) error {
	live, err := q.CountAccountSessions(ctx, db.CountAccountSessionsParams{AccountID: account, Now: s.Now().Unix()})
	if err != nil || live > 0 {
		return err
	}
	return q.ClearAccountForgeTokens(ctx, account)
}

// ---- invites ----

func validRole(role string) error {
	if role != RoleAdmin && role != RoleMember {
		return apierr.BadRequest("invalid_role", "role must be admin or member")
	}
	return nil
}

// CreateInvite creates an invite and returns its code (shown once). ttl <= 0 means DefaultInviteTTL.
func (s *Service) CreateInvite(ctx context.Context, by db.Account, role string, ttl time.Duration) (db.Invite, string, error) {
	if err := validRole(role); err != nil {
		return db.Invite{}, "", err
	}
	if ttl <= 0 {
		ttl = DefaultInviteTTL
	}
	code := secretbox.NewToken(InvitePrefix)
	now := s.Now()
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

func getAccount(ctx context.Context, q *db.Queries, id int64) (db.Account, error) {
	acc, err := q.GetAccount(ctx, id)
	if store.IsNotFound(err) {
		return acc, apierr.NotFound("user_not_found", "account %d not found", id)
	}
	return acc, err
}

// ensureNotLastAdmin returns denied if acc is the only admin.
func ensureNotLastAdmin(ctx context.Context, q *db.Queries, acc db.Account, denied *apierr.Error) error {
	if acc.Role != RoleAdmin {
		return nil
	}
	n, err := q.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n <= 1 {
		return denied
	}
	return nil
}

// Patch changes an account. Nil fields stay as they are.
type Patch struct {
	Role *string // RoleAdmin or RoleMember (case-insensitive)
	Name *string
}

// Update applies a patch in one transaction. The last admin can't be demoted. Names are display
// names: they needn't be unique, and logins never overwrite them (a new account starts with its
// forge username).
func (s *Service) Update(ctx context.Context, id int64, p Patch) (db.Account, error) {
	if p.Role == nil && p.Name == nil {
		return db.Account{}, apierr.BadRequest("nothing_to_change", "set role, name or both")
	}
	var role, name string
	if p.Name != nil {
		var err error
		if name, err = CleanName(*p.Name); err != nil {
			return db.Account{}, err
		}
	}
	if p.Role != nil {
		role = strings.ToLower(*p.Role)
		if err := validRole(role); err != nil {
			return db.Account{}, err
		}
	}
	var acc db.Account
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if acc, err = getAccount(ctx, q, id); err != nil {
			return err
		}
		if p.Role != nil && role != acc.Role {
			if role == RoleMember {
				denied := apierr.Conflict("last_admin", "the last admin can't be demoted").WithHint("Promote another account first.")
				if err := ensureNotLastAdmin(ctx, q, acc, denied); err != nil {
					return err
				}
			}
			if err := q.SetAccountRole(ctx, db.SetAccountRoleParams{Role: role, ID: id}); err != nil {
				return err
			}
			acc.Role = role
		}
		if p.Name != nil {
			if err := q.SetAccountName(ctx, db.SetAccountNameParams{Name: name, ID: id}); err != nil {
				return err
			}
			acc.Name = name
		}
		return nil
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

// Remove deletes an account: identities, sessions, namespace memberships and the project tokens it
// created go with it (foreign-key cascades). Its identities' personal namespaces are disabled; orgs
// stay enabled, orphaned if it was their last member (ADR-0009).
func (s *Service) Remove(ctx context.Context, id int64) error {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		acc, err := getAccount(ctx, q, id)
		if err != nil {
			return err
		}
		if err := ensureNotLastAdmin(ctx, q, acc, apierr.Conflict("last_admin", "the last admin can't be removed")); err != nil {
			return err
		}
		if err := q.DeleteAccount(ctx, id); err != nil {
			return err
		}
		return s.disableMemberlessPersonal(ctx, q)
	})
	if err == nil {
		s.changed(id)
	}
	return err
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
		s.changed(accountID)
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
