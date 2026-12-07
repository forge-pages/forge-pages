package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

const loginTTL = 15 * time.Minute

// LoginStart tells the CLI how to continue a login.
type LoginStart struct {
	RequestID               string `json:"request_id"`
	Mode                    string `json:"mode"` // device | browser
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	UserCode                string `json:"user_code,omitempty"`
	BrowserURL              string `json:"browser_url,omitempty"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
}

// PollResult is the state of a login request.
type PollResult struct {
	Status       string `json:"status"` // pending | done
	SessionToken string `json:"session_token,omitempty"`
	// LinkedTo is set instead of SessionToken when the login linked an identity to an account
	// that was already logged in: the caller keeps its session.
	LinkedTo *int64        `json:"-"`
	Account  *db.Account   `json:"-"`
	Identity *forge.User   `json:"-"`
	Error    *apierr.Error `json:"-"`
}

// StartLogin begins a login on a forge. linkTo is set when a logged-in account links another identity.
func (s *Service) StartLogin(ctx context.Context, forgeHost, invite string, linkTo *db.Account, mode string) (*LoginStart, error) {
	f, err := s.forge(forgeHost)
	if err != nil {
		return nil, err
	}
	id := secretbox.RandomID(16)
	now := s.now()
	params := db.CreateLoginRequestParams{
		ID: id, Forge: f.Host(), CreatedAt: now.Unix(), ExpiresAt: now.Add(loginTTL).Unix(), PollInterval: 2,
	}
	if invite != "" {
		params.InviteCode = &invite
	}
	if linkTo != nil {
		params.LinkAccountID = &linkTo.ID
	}
	useDevice := f.DeviceFlow() && mode != "browser"
	if mode == "device" && !f.DeviceFlow() {
		return nil, apierr.BadRequest("device_flow_unsupported", "%s doesn't support the device flow on this server", f.Host())
	}
	if !useDevice {
		params.Kind = "browser"
		if err := s.Store.CreateLoginRequest(ctx, params); err != nil {
			return nil, err
		}
		return &LoginStart{
			RequestID: id, Mode: "browser", Interval: 2, ExpiresIn: int(loginTTL.Seconds()),
			BrowserURL: s.Cfg.PublicURL + "/auth/" + f.Host() + "/start?req=" + id,
		}, nil
	}
	da, err := f.OAuthConfig(s.CallbackURL(f.Host())).DeviceAuth(s.oauthCtx(ctx))
	if err != nil {
		return nil, apierr.BadGateway("forge_error", "starting device login on %s failed: %v", f.Host(), err).
			WithHint("If the forge doesn't support the device flow, set oauth.device_flow: false for it in the server config.")
	}
	interval := int(da.Interval)
	if interval <= 0 {
		interval = 5
	}
	params.Kind = "device"
	params.DeviceCode = &da.DeviceCode
	params.PollInterval = int64(interval)
	if !da.Expiry.IsZero() && da.Expiry.Before(now.Add(loginTTL)) {
		params.ExpiresAt = da.Expiry.Unix()
	}
	if err := s.Store.CreateLoginRequest(ctx, params); err != nil {
		return nil, err
	}
	return &LoginStart{
		RequestID: id, Mode: "device", VerificationURI: da.VerificationURI, VerificationURIComplete: da.VerificationURIComplete,
		UserCode: da.UserCode, Interval: interval, ExpiresIn: int(time.Unix(params.ExpiresAt, 0).Sub(now).Seconds()),
	}, nil
}

// Poll advances a login request. For device logins it asks the forge at most once per interval.
// A finished request returns its session token once and is then deleted.
func (s *Service) Poll(ctx context.Context, id string) (*PollResult, error) {
	req, err := s.Store.GetLoginRequest(ctx, id)
	if store.IsNotFound(err) || (err == nil && req.ExpiresAt < s.now().Unix()) {
		return nil, apierr.NotFound("login_expired", "login request not found or expired").WithHint("Start again with: git pages login")
	}
	if err != nil {
		return nil, err
	}
	switch req.Status {
	case "done":
		tok, err := s.Box.Open(req.SessionToken)
		if err != nil {
			return nil, err
		}
		_ = s.Store.DeleteLoginRequest(ctx, id)
		return &PollResult{Status: "done", SessionToken: tok, LinkedTo: req.LinkAccountID}, nil
	case "failed":
		_ = s.Store.DeleteLoginRequest(ctx, id)
		e := &apierr.Error{Status: http.StatusForbidden, Code: deref(req.ErrorCode), Message: deref(req.ErrorMessage)}
		if e.Code == "" {
			e.Code = "login_failed"
		}
		return nil, e
	}
	if req.Kind != "device" || req.NextPollAt > s.now().Unix() || req.DeviceCode == nil {
		return &PollResult{Status: "pending"}, nil
	}
	f, err := s.forge(req.Forge)
	if err != nil {
		return nil, err
	}
	tok, oerr, err := s.pollDevice(ctx, f, *req.DeviceCode)
	if err != nil {
		return nil, apierr.BadGateway("forge_error", "polling %s failed: %v", f.Host(), err)
	}
	switch oerr {
	case "":
	case "authorization_pending":
		_ = s.Store.SetLoginRequestPoll(ctx, db.SetLoginRequestPollParams{PollInterval: req.PollInterval, NextPollAt: s.now().Unix() + req.PollInterval, ID: id})
		return &PollResult{Status: "pending"}, nil
	case "slow_down":
		iv := req.PollInterval + 5
		_ = s.Store.SetLoginRequestPoll(ctx, db.SetLoginRequestPollParams{PollInterval: iv, NextPollAt: s.now().Unix() + iv, ID: id})
		return &PollResult{Status: "pending"}, nil
	default:
		_ = s.Store.DeleteLoginRequest(ctx, id)
		return nil, apierr.Forbidden("login_failed", "%s rejected the login: %s", f.Host(), oerr)
	}
	session, err := s.completeLogin(ctx, req, f, tok)
	if err != nil {
		_ = s.Store.DeleteLoginRequest(ctx, id)
		return nil, err
	}
	_ = s.Store.DeleteLoginRequest(ctx, id)
	return &PollResult{Status: "done", SessionToken: session, LinkedTo: req.LinkAccountID}, nil
}

// pollDevice performs one device-code token request (RFC 8628 §3.4). It returns the OAuth error code
// for pending/denied states instead of failing.
func (s *Service) pollDevice(ctx context.Context, f forge.Forge, deviceCode string) (*oauth2.Token, string, error) {
	conf := f.OAuthConfig(s.CallbackURL(f.Host()))
	form := url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {deviceCode},
		"client_id":   {conf.ClientID},
	}
	if conf.ClientSecret != "" {
		form.Set("client_secret", conf.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, conf.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := s.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, "", fmt.Errorf("unexpected token response (HTTP %d)", resp.StatusCode)
	}
	if r.Error != "" {
		return nil, r.Error, nil
	}
	if r.AccessToken == "" {
		return nil, "", fmt.Errorf("token response without access_token (HTTP %d)", resp.StatusCode)
	}
	t := &oauth2.Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken}
	if r.ExpiresIn > 0 {
		t.Expiry = s.now().Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	return t, "", nil
}

// BrowserStart prepares PKCE for a browser login and returns the forge's authorization URL.
func (s *Service) BrowserStart(ctx context.Context, forgeHost, reqID string) (string, error) {
	req, err := s.Store.GetLoginRequest(ctx, reqID)
	if err != nil || req.Kind != "browser" || req.Status != "pending" || req.ExpiresAt < s.now().Unix() || !strings.EqualFold(req.Forge, forgeHost) {
		return "", apierr.NotFound("login_expired", "this login link is invalid or expired").WithHint("Start again with: git pages login")
	}
	f, err := s.forge(req.Forge)
	if err != nil {
		return "", err
	}
	state := secretbox.RandomID(16)
	verifier := oauth2.GenerateVerifier()
	if err := s.Store.SetLoginRequestPKCE(ctx, db.SetLoginRequestPKCEParams{OauthState: &state, PkceVerifier: &verifier, ID: reqID}); err != nil {
		return "", err
	}
	return f.OAuthConfig(s.CallbackURL(f.Host())).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), nil
}

// BrowserCallback finishes a browser login. The CLI picks up the session by polling.
func (s *Service) BrowserCallback(ctx context.Context, forgeHost, state, code, oauthErr string) error {
	if state == "" {
		return apierr.BadRequest("invalid_state", "missing state parameter")
	}
	req, err := s.Store.GetLoginRequestByState(ctx, &state)
	if err != nil || req.Status != "pending" || req.ExpiresAt < s.now().Unix() || !strings.EqualFold(req.Forge, forgeHost) {
		return apierr.NotFound("login_expired", "this login is invalid or expired").WithHint("Start again with: git pages login")
	}
	fail := func(e *apierr.Error) error {
		_ = s.Store.FailLoginRequest(ctx, db.FailLoginRequestParams{ErrorCode: &e.Code, ErrorMessage: store.Ptr(e.Error()), ID: req.ID})
		return e
	}
	if oauthErr != "" {
		return fail(apierr.Forbidden("login_failed", "%s rejected the login: %s", forgeHost, oauthErr))
	}
	f, err := s.forge(req.Forge)
	if err != nil {
		return err
	}
	tok, err := f.OAuthConfig(s.CallbackURL(f.Host())).Exchange(s.oauthCtx(ctx), code, oauth2.VerifierOption(deref(req.PkceVerifier)))
	if err != nil {
		return fail(apierr.BadGateway("forge_error", "exchanging the authorization code with %s failed: %v", f.Host(), err))
	}
	session, err := s.completeLogin(ctx, req, f, tok)
	if err != nil {
		if e, ok := apierr.As(err); ok {
			return fail(e)
		}
		return err
	}
	return s.Store.CompleteLoginRequest(ctx, db.CompleteLoginRequestParams{SessionToken: s.Box.Seal(session), ID: req.ID})
}

// completeLogin maps the forge user to an account (existing identity, link, first-login admin, or invite)
// and creates a session, except when linking: the account is logged in already.
func (s *Service) completeLogin(ctx context.Context, req db.LoginRequest, f forge.Forge, tok *oauth2.Token) (string, error) {
	user, err := f.CurrentUser(ctx, tok.AccessToken)
	if err != nil {
		return "", apierr.BadGateway("forge_error", "reading your %s user failed: %v", f.Host(), err)
	}
	now := s.now()
	var expiry *int64
	if !tok.Expiry.IsZero() {
		expiry = store.Ptr(tok.Expiry.Unix())
	}
	access, refresh := s.Box.Seal(tok.AccessToken), s.Box.Seal(tok.RefreshToken)
	var session string
	var accountID, identityID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		ident, err := q.GetIdentity(ctx, db.GetIdentityParams{Forge: f.Host(), ForgeUserID: user.ID})
		switch {
		case err == nil:
			if req.LinkAccountID != nil && *req.LinkAccountID != ident.AccountID {
				return apierr.Conflict("identity_linked", "%s user %q is already linked to another account", f.Host(), user.Username)
			}
			accountID, identityID = ident.AccountID, ident.ID
			if err := q.UpdateIdentityLogin(ctx, db.UpdateIdentityLoginParams{
				Username: user.Username, AccessToken: access, RefreshToken: refresh, TokenExpiry: expiry, UpdatedAt: now.Unix(), ID: ident.ID,
			}); err != nil {
				return err
			}
		case !store.IsNotFound(err):
			return err
		case req.LinkAccountID != nil:
			accountID = *req.LinkAccountID
		default:
			n, err := q.CountAccounts(ctx)
			if err != nil {
				return err
			}
			role := RoleAdmin // first login wins (ADR-0008)
			var invite *db.Invite
			if n > 0 {
				code := deref(req.InviteCode)
				if code == "" {
					return apierr.Forbidden("not_invited", "%s user %q has no account on this server", f.Host(), user.Username).
						WithHint("Ask an admin for an invite, then run: git pages login --invite <code>")
				}
				inv, err := q.GetInviteByHash(ctx, secretbox.Hash(code))
				if err != nil || inv.RedeemedAt != nil || inv.ExpiresAt <= now.Unix() {
					return apierr.Forbidden("invite_invalid", "the invite code is invalid, expired or already used")
				}
				role, invite = inv.Role, &inv
			}
			acc, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: user.Username, Role: role, CreatedAt: now.Unix()})
			if err != nil {
				return err
			}
			accountID = acc.ID
			if invite != nil {
				n, err := q.RedeemInvite(ctx, db.RedeemInviteParams{RedeemedAt: store.Ptr(now.Unix()), RedeemedBy: &acc.ID, ID: invite.ID, ExpiresAt: now.Unix()})
				if err != nil {
					return err
				}
				if n != 1 {
					return apierr.Forbidden("invite_invalid", "the invite code was just used by someone else")
				}
			}
		}
		if ident.ID == 0 || ident.AccountID != accountID {
			created, err := q.CreateIdentity(ctx, db.CreateIdentityParams{
				AccountID: accountID, Forge: f.Host(), ForgeUserID: user.ID, Username: user.Username,
				AccessToken: access, RefreshToken: refresh, TokenExpiry: expiry, CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
			})
			if err != nil {
				return err
			}
			identityID = created.ID
		}
		if req.LinkAccountID != nil {
			return nil
		}
		session, err = s.createSession(ctx, q, accountID)
		return err
	})
	if err != nil {
		return "", err
	}
	if s.Namespaces != nil {
		if err := s.Namespaces.EnablePersonal(ctx, f, tok.AccessToken, user, identityID, accountID); err != nil {
			s.Log.Warn("auto-enabling personal namespace failed", "forge", f.Host(), "user", user.Username, "err", err)
		}
	}
	s.Log.Info("login", "forge", f.Host(), "user", user.Username, "account", accountID)
	return session, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
