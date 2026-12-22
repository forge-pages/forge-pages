package accounts

import (
	"context"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// ManagementStatePrefix marks the OAuth states of dashboard logins, which share the forge callback with
// CLI logins.
const ManagementStatePrefix = "web_"

func (s *Service) BeginManagement(ctx context.Context, ip, host, invite, destination, binding string, link *db.Session) (string, error) {
	f, err := s.loginForge(host)
	if err != nil {
		return "", err
	}
	if len(invite) > 64 {
		return "", apierr.BadRequest("invite_invalid", "invite too long")
	}
	if err := s.allowStart(ip, "dashboard", &s.browserStarts); err != nil {
		return "", err
	}
	state := ManagementStatePrefix + secretbox.RandomID(24)
	now := s.Now()
	p := db.CreateBrowserLoginParams{StateHash: secretbox.Hash(state), BindingHash: secretbox.Hash(binding), Forge: f.Host(), Verifier: oauth2.GenerateVerifier(), ReturnTo: destination, ExpiresAt: now.Add(loginTTL).Unix()}
	if invite != "" {
		p.InviteHash = store.Ptr(secretbox.Hash(invite))
	}
	if link != nil {
		p.LinkSession = &link.TokenHash
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.CreateBrowserLogin(ctx, p); err != nil {
			return err
		}
		return q.TrimBrowserLogins(ctx, db.TrimBrowserLoginsParams{Now: now.Unix(), MaxPending: maxPendingLogins})
	})
	if err != nil {
		return "", err
	}
	return f.OAuthConfig(s.Cfg.OAuthCallbackURL(f.Host())).AuthCodeURL(state, oauth2.S256ChallengeOption(p.Verifier)), nil
}

func (s *Service) FinishManagement(ctx context.Context, host, state, binding, code, userAgent string) (string, string, error) {
	row, err := s.Store.ConsumeManagementLogin(ctx, db.ConsumeManagementLoginParams{StateHash: secretbox.Hash(state), BindingHash: secretbox.Hash(binding), Forge: host, Now: s.Now().Unix()})
	if store.IsNotFound(err) {
		return "", "", expiredLogin()
	}
	if err != nil {
		return "", "", err
	}
	if code == "" {
		return "", row.ReturnTo, apierr.Forbidden("login_failed", "login denied")
	}
	f, err := s.loginForge(host)
	if err != nil {
		return "", row.ReturnTo, err
	}
	tok, err := f.OAuthConfig(s.Cfg.OAuthCallbackURL(host)).Exchange(s.Creds.OAuthContext(ctx), code, oauth2.VerifierOption(row.Verifier))
	if err != nil {
		return "", row.ReturnTo, apierr.BadGateway("forge_error", "code exchange failed")
	}
	req := db.LoginRequest{InviteHash: row.InviteHash}
	session, err := s.completeLogin(ctx, req, f, tok, &row, userAgent)
	return session, row.ReturnTo, err
}

func (s *Service) RevokeSessions(ctx context.Context, account, keep int64) error {
	defer s.changed(account)
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		if _, err := getAccount(ctx, q, account); err != nil {
			return err
		}
		if err := q.DeleteOtherSessions(ctx, db.DeleteOtherSessionsParams{AccountID: account, KeepID: keep}); err != nil {
			return err
		}
		// The session to keep may be gone: another one can have revoked it meanwhile.
		return s.dropUnusedForgeTokens(ctx, q, account)
	})
}
