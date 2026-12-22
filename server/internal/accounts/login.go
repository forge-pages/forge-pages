package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Login kinds (login_requests.kind) and modes a client may ask for.
const (
	LoginDevice  = apitypes.LoginModeDevice  // OAuth device authorization grant
	LoginBrowser = apitypes.LoginModeBrowser // browser redirect with PKCE
)

// Login request statuses (login_requests.status).
const (
	loginPending = "pending"
	loginDone    = "done" // browser login: OAuth finished, awaiting the CLI's confirmation
	loginFailed  = "failed"
)

// Poll statuses reported to the client.
const (
	PollPending              = apitypes.LoginPending
	PollConfirmationRequired = apitypes.LoginConfirmationRequired
	PollDone                 = apitypes.LoginDone
)

const (
	loginTTL           = 15 * time.Minute
	maxPendingLogins   = 512
	maxStartsPerSecond = 30
	maxStartsPerIP     = 30 // per minute
	loginIDLength      = 32 // 16 random bytes, hex encoded
)

// LoginStart tells the client how to continue a login.
type LoginStart = apitypes.LoginStart

// PollResult is the state of a login request.
type PollResult struct {
	Status       string // PollPending, PollConfirmationRequired or PollDone
	SessionToken string
	// LinkedTo is set instead of SessionToken when the login linked an identity to an account
	// that was already logged in: the caller keeps its session.
	LinkedTo *int64
}

// StartLogin begins a login on a forge for a client IP. linkTo is set when a logged-in account links another
// identity.
func (s *Service) StartLogin(ctx context.Context, ip, forgeHost, invite string, linkTo *db.Account, mode string) (*LoginStart, error) {
	f, err := s.loginForge(forgeHost)
	if err != nil {
		return nil, err
	}
	if len(invite) > 64 {
		return nil, apierr.BadRequest("invite_invalid", "the invite code is too long")
	}
	useDevice := f.DeviceFlow() && mode != LoginBrowser
	if mode == LoginDevice && !useDevice {
		return nil, apierr.BadRequest("device_flow_unsupported", "%s doesn't support the device flow on this server", f.Host())
	}
	if err := s.allowStart(ip, "cli", &s.cliStarts); err != nil {
		return nil, err
	}
	id := secretbox.RandomID(loginIDLength / 2)
	now := s.Now()
	params := db.CreateLoginRequestParams{
		ID: secretbox.Hash(id), Forge: f.Host(), CreatedAt: now.Unix(), ExpiresAt: now.Add(loginTTL).Unix(),
		Kind: LoginDevice, PollInterval: 2, MaxPending: maxPendingLogins,
	}
	if invite != "" {
		params.InviteHash = store.Ptr(secretbox.Hash(invite))
	}
	if linkTo != nil {
		params.LinkAccountID = &linkTo.ID
	}
	var browserHandle string
	if !useDevice {
		params.Kind = LoginBrowser
		browserHandle = secretbox.RandomID(loginIDLength / 2)
		params.BrowserHandle = store.Ptr(secretbox.Hash(browserHandle))
	}
	n, err := s.Store.CreateLoginRequest(ctx, params)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, loginBusy()
	}
	if !useDevice {
		return &LoginStart{
			RequestID: id, Mode: LoginBrowser, Interval: 2, ExpiresIn: int(loginTTL.Seconds()),
			BrowserURL: s.Cfg.PublicURL + "/auth/" + f.Host() + "/start?req=" + browserHandle,
		}, nil
	}
	da, err := f.OAuthConfig(s.Cfg.OAuthCallbackURL(f.Host())).DeviceAuth(s.Creds.OAuthContext(ctx))
	if err != nil {
		_ = s.Store.DeleteLoginRequest(context.WithoutCancel(ctx), params.ID)
		return nil, apierr.BadGateway("forge_error", "starting device login on %s failed: %v", f.Host(), err).
			WithHint("If the forge doesn't support the device flow, set oauth.device_flow: false for it in the server config.")
	}
	interval := int(da.Interval)
	if interval <= 0 {
		interval = 5
	}
	if !da.Expiry.IsZero() && da.Expiry.Before(now.Add(loginTTL)) {
		params.ExpiresAt = da.Expiry.Unix()
	}
	if err := s.Store.SetLoginRequestDevice(ctx, db.SetLoginRequestDeviceParams{
		ID: params.ID, DeviceCode: &da.DeviceCode, PollInterval: int64(interval), ExpiresAt: params.ExpiresAt,
	}); err != nil {
		_ = s.Store.DeleteLoginRequest(context.WithoutCancel(ctx), params.ID)
		return nil, err
	}
	return &LoginStart{
		RequestID: id, Mode: LoginDevice, VerificationURI: da.VerificationURI, VerificationURIComplete: da.VerificationURIComplete,
		UserCode: da.UserCode, Interval: interval, ExpiresIn: int(time.Unix(params.ExpiresAt, 0).Sub(now).Seconds()),
	}, nil
}

// NewStartLimiter returns the limiter of Service.Starts. Dashboard and CLI logins count separately.
func NewStartLimiter(now func() time.Time) *throttle.Limiter {
	return throttle.New(maxStartsPerIP, 2*maxStartsPerIP, now)
}

// allowStart counts a login start against the client's limit and then against the shared one.
func (s *Service) allowStart(ip, kind string, all *startLimiter) error {
	if wait, ok := s.Starts.Hit(ip, kind); !ok {
		return apierr.TooManyRequests("login_busy", "too many logins were started from your network, try again in %s", wait).WithRetryAfter(wait)
	}
	if !all.allow(s.Now()) {
		return loginBusy()
	}
	return nil
}

// startLimiter allows maxStartsPerSecond login starts per second.
type startLimiter struct {
	mu     sync.Mutex
	second int64
	starts int
}

func (l *startLimiter) allow(now time.Time) bool {
	second := now.Unix()
	l.mu.Lock()
	defer l.mu.Unlock()
	if second != l.second {
		l.second, l.starts = second, 0
	}
	if l.starts >= maxStartsPerSecond {
		return false
	}
	l.starts++
	return true
}

func loginBusy() *apierr.Error {
	return apierr.TooManyRequests("login_busy", "too many login requests, try again later")
}

// Poll advances a login request. For device logins it asks the forge at most once per interval.
// For browser logins it requires the confirmation shown after OAuth before creating a session.
func (s *Service) Poll(ctx context.Context, id, confirmation, userAgent string) (*PollResult, error) {
	if len(id) != loginIDLength {
		return nil, expiredLogin()
	}
	id = secretbox.Hash(id)
	req, err := s.Store.GetLoginRequest(ctx, id)
	if store.IsNotFound(err) || (err == nil && req.ExpiresAt <= s.Now().Unix()) {
		return nil, expiredLogin()
	}
	if err != nil {
		return nil, err
	}
	switch req.Status {
	case loginDone:
		return s.finishBrowserLogin(ctx, req.ID, confirmation, userAgent)
	case loginFailed:
		_ = s.Store.DeleteLoginRequest(ctx, id)
		e := &apierr.Error{Status: http.StatusForbidden, Code: deref(req.ErrorCode), Message: deref(req.ErrorMessage)}
		if e.Code == "" {
			e.Code = "login_failed"
		}
		return nil, e
	}
	if req.Kind != LoginDevice || req.NextPollAt > s.Now().Unix() || req.DeviceCode == nil {
		return &PollResult{Status: PollPending}, nil
	}
	n, err := s.Store.ClaimDevicePoll(ctx, db.ClaimDevicePollParams{ID: id, Now: s.Now().Unix()})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return &PollResult{Status: PollPending}, nil
	}
	f, err := s.loginForge(req.Forge)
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
		return &PollResult{Status: PollPending}, nil
	case "slow_down":
		iv := req.PollInterval + 5
		_ = s.Store.SetLoginRequestPoll(ctx, db.SetLoginRequestPollParams{PollInterval: iv, NextPollAt: s.Now().Unix() + iv, ID: id})
		return &PollResult{Status: PollPending}, nil
	default:
		_ = s.Store.DeleteLoginRequest(ctx, id)
		return nil, apierr.Forbidden("login_failed", "%s rejected the login: %s", f.Host(), oerr)
	}
	session, err := s.completeLogin(ctx, req, f, tok, nil, userAgent)
	if err != nil {
		_ = s.Store.DeleteLoginRequest(ctx, id)
		return nil, err
	}
	_ = s.Store.DeleteLoginRequest(ctx, id)
	return &PollResult{Status: PollDone, SessionToken: session, LinkedTo: req.LinkAccountID}, nil
}

func expiredLogin() *apierr.Error {
	return apierr.NotFound("login_expired", "login request not found or expired").WithHint("Start again with: git pages login")
}

func (s *Service) finishBrowserLogin(ctx context.Context, id, confirmation, userAgent string) (*PollResult, error) {
	if confirmation == "" {
		return &PollResult{Status: PollConfirmationRequired}, nil
	}
	if len(confirmation) != loginIDLength {
		return nil, apierr.BadRequest("invalid_login_confirmation", "the browser confirmation code is invalid")
	}
	req, err := s.Store.ConsumeBrowserLogin(ctx, db.ConsumeBrowserLoginParams{
		ID: id, ConfirmationHash: store.Ptr(secretbox.Hash(confirmation)), Now: s.Now().Unix(),
	})
	if store.IsNotFound(err) {
		return nil, apierr.BadRequest("invalid_login_confirmation", "the browser confirmation code is invalid or expired")
	}
	if err != nil {
		return nil, err
	}
	f, err := s.loginForge(req.Forge)
	if err != nil {
		return nil, err
	}
	raw, err := s.Box.Open(req.OauthToken)
	if err != nil {
		return nil, err
	}
	var tok oauth2.Token
	if err := json.Unmarshal([]byte(raw), &tok); err != nil {
		return nil, err
	}
	session, err := s.completeLogin(ctx, req, f, &tok, nil, userAgent)
	if err != nil {
		return nil, err
	}
	return &PollResult{Status: PollDone, SessionToken: session, LinkedTo: req.LinkAccountID}, nil
}

// pollDevice performs one device-code token request (RFC 8628 §3.4). It returns the OAuth error code
// for pending/denied states instead of failing.
func (s *Service) pollDevice(ctx context.Context, f forge.Forge, deviceCode string) (*oauth2.Token, string, error) {
	conf := f.OAuthConfig(s.Cfg.OAuthCallbackURL(f.Host()))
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
	resp, err := s.HTTPClient.Do(req)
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
		t.Expiry = s.Now().Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	return t, "", nil
}

// BrowserStart prepares PKCE for a browser login and returns the forge's authorization URL.
func (s *Service) BrowserStart(ctx context.Context, forgeHost, handle string) (string, error) {
	if len(handle) != loginIDLength {
		return "", expiredLogin()
	}
	req, err := s.Store.GetLoginRequestByBrowserHandle(ctx, store.Ptr(secretbox.Hash(handle)))
	if err != nil || req.Kind != LoginBrowser || req.Status != loginPending || req.ExpiresAt <= s.Now().Unix() || !strings.EqualFold(req.Forge, forgeHost) {
		return "", apierr.NotFound("login_expired", "this login link is invalid or expired").WithHint("Start again with: git pages login")
	}
	f, err := s.loginForge(req.Forge)
	if err != nil {
		return "", err
	}
	state, verifier, err := s.browserPKCE(ctx, req)
	if err != nil {
		return "", err
	}
	return f.OAuthConfig(s.Cfg.OAuthCallbackURL(f.Host())).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), nil
}

// browserPKCE returns the login's random OAuth state and PKCE verifier, creating them on the
// first visit of the browser link. Concurrent first visits agree on the pair that was stored.
func (s *Service) browserPKCE(ctx context.Context, req db.LoginRequest) (state, verifier string, err error) {
	if req.OauthState != nil && req.PkceVerifier != nil {
		return *req.OauthState, *req.PkceVerifier, nil
	}
	state, verifier = secretbox.RandomID(loginIDLength/2), oauth2.GenerateVerifier()
	n, err := s.Store.SetLoginRequestPKCE(ctx, db.SetLoginRequestPKCEParams{OauthState: &state, PkceVerifier: &verifier, ID: req.ID})
	if err != nil {
		return "", "", err
	}
	if n > 0 {
		return state, verifier, nil
	}
	req, err = s.Store.GetLoginRequest(ctx, req.ID)
	if err != nil || req.Status != loginPending || req.OauthState == nil || req.PkceVerifier == nil {
		return "", "", expiredLogin()
	}
	return *req.OauthState, *req.PkceVerifier, nil
}

// BrowserCallback exchanges the OAuth code and returns a separate confirmation for the CLI.
func (s *Service) BrowserCallback(ctx context.Context, forgeHost, state, code, oauthErr string) (string, error) {
	if len(state) != loginIDLength {
		return "", apierr.BadRequest("invalid_state", "invalid state parameter")
	}
	req, err := s.Store.GetLoginRequestByState(ctx, &state)
	if err != nil || req.Status != loginPending || req.ExpiresAt <= s.Now().Unix() || !strings.EqualFold(req.Forge, forgeHost) {
		return "", expiredLogin()
	}
	fail := func(e *apierr.Error) error {
		_ = s.Store.FailLoginRequest(ctx, db.FailLoginRequestParams{ErrorCode: &e.Code, ErrorMessage: store.Ptr(e.Error()), ID: req.ID})
		return e
	}
	if oauthErr != "" {
		return "", fail(apierr.Forbidden("login_failed", "%s rejected the login", req.Forge))
	}
	f, err := s.loginForge(req.Forge)
	if err != nil {
		return "", err
	}
	tok, err := f.OAuthConfig(s.Cfg.OAuthCallbackURL(f.Host())).Exchange(s.Creds.OAuthContext(ctx), code, oauth2.VerifierOption(deref(req.PkceVerifier)))
	if err != nil {
		return "", fail(apierr.BadGateway("forge_error", "exchanging the authorization code with %s failed", f.Host()))
	}
	raw, err := json.Marshal(tok) //nolint:gosec // G117: the serialized token is sealed before storage and is never returned
	if err != nil {
		return "", err
	}
	confirmation := secretbox.RandomID(loginIDLength / 2)
	n, err := s.Store.CompleteBrowserLogin(ctx, db.CompleteBrowserLoginParams{
		OauthToken: s.Box.Seal(string(raw)), ConfirmationHash: store.Ptr(secretbox.Hash(confirmation)),
		OauthState: &state, Now: s.Now().Unix(),
	})
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", expiredLogin()
	}
	return confirmation, nil
}

// completeLogin maps the forge user to an account (existing identity, link, first-login admin, or invite)
// and creates a session, except when linking: the account is logged in already.
func (s *Service) completeLogin(ctx context.Context, req db.LoginRequest, f forge.Forge, tok *oauth2.Token, browser *db.BrowserLogin, userAgent string) (string, error) {
	user, err := f.CurrentUser(ctx, tok.AccessToken)
	if err != nil {
		return "", apierr.BadGateway("forge_error", "reading your %s user failed: %v", f.Host(), err)
	}
	now := s.Now()
	var expiry *int64
	if !tok.Expiry.IsZero() {
		expiry = store.Ptr(tok.Expiry.Unix())
	}
	access, refresh := s.Box.Seal(tok.AccessToken), s.Box.Seal(tok.RefreshToken)
	var session string
	var accountID, identityID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if browser != nil && browser.LinkSession != nil {
			sess, e := q.GetSessionByHash(ctx, *browser.LinkSession)
			if e != nil || sess.Client != ClientBrowser || sess.ExpiresAt <= s.Now().Unix() {
				return expiredLogin()
			}
			req.LinkAccountID = &sess.AccountID
		}
		ident, found, err := s.resolveAccount(ctx, q, req, f, user)
		if err != nil {
			return err
		}
		accountID = ident.AccountID
		if found {
			identityID = ident.ID
			if err := q.UpdateIdentityLogin(ctx, db.UpdateIdentityLoginParams{
				Username: user.Username, AccessToken: access, RefreshToken: refresh, TokenExpiry: expiry, UpdatedAt: now.Unix(), ID: ident.ID,
			}); err != nil {
				return err
			}
		} else {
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
		client := ClientCLI
		if browser != nil {
			client = ClientBrowser
		}
		session, err = s.createSession(ctx, q, accountID, client, userAgent)
		return err
	})
	if err != nil {
		return "", err
	}
	if req.LinkAccountID != nil {
		s.changed(accountID) // the new identity may grant more
	}
	if s.Namespaces != nil {
		if err := s.Namespaces.EnablePersonal(ctx, f, tok.AccessToken, user, identityID, accountID); err != nil {
			s.Log.Warn("auto-enabling personal namespace failed", "forge", f.Host(), "user", user.Username, "err", err)
		}
	}
	s.Log.Info("login", "forge", f.Host(), "user", user.Username, "account", accountID)
	return session, nil
}

// resolveAccount finds the account a forge user logs in to. found reports an identity that is
// already linked (to that account); otherwise ident only carries the AccountID to link the user
// to: the account being linked, or a new one (the server's first, or from an invite).
func (s *Service) resolveAccount(ctx context.Context, q *db.Queries, req db.LoginRequest, f forge.Forge, user forge.User) (ident db.ForgeIdentity, found bool, err error) {
	ident, err = q.GetIdentity(ctx, db.GetIdentityParams{Forge: f.Host(), ForgeUserID: user.ID})
	switch {
	case err == nil:
		if req.LinkAccountID != nil && *req.LinkAccountID != ident.AccountID {
			return ident, false, apierr.Conflict("identity_linked", "%s user %q is already linked to another account", f.Host(), user.Username)
		}
		return ident, true, nil
	case !store.IsNotFound(err):
		return ident, false, err
	case req.LinkAccountID != nil:
		return db.ForgeIdentity{AccountID: *req.LinkAccountID}, false, nil
	}
	acc, err := s.newAccount(ctx, q, req, f, user)
	return db.ForgeIdentity{AccountID: acc.ID}, false, err
}

// newAccount creates the account of a forge user without one: the very first login becomes admin
// (ADR-0008), everyone else needs an invite.
func (s *Service) newAccount(ctx context.Context, q *db.Queries, req db.LoginRequest, f forge.Forge, user forge.User) (db.Account, error) {
	n, err := q.CountAccounts(ctx)
	if err != nil {
		return db.Account{}, err
	}
	now := s.Now().Unix()
	if n == 0 {
		return q.CreateAccount(ctx, db.CreateAccountParams{Name: user.Username, Role: RoleAdmin, CreatedAt: now})
	}
	if req.InviteHash == nil {
		return db.Account{}, apierr.Forbidden("not_invited", "%s user %q has no account on this server", f.Host(), user.Username).
			WithHint("Ask an admin for an invite, then run: git pages login --invite <code>")
	}
	inv, err := q.GetInviteByHash(ctx, *req.InviteHash)
	if err != nil || inv.RedeemedAt != nil || inv.ExpiresAt <= now {
		return db.Account{}, apierr.Forbidden("invite_invalid", "the invite code is invalid, expired or already used")
	}
	acc, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: user.Username, Role: inv.Role, CreatedAt: now})
	if err != nil {
		return acc, err
	}
	return acc, redeemInvite(ctx, q, inv, acc, now)
}

// redeemInvite marks an invite used by a new account, unless someone else just used it.
func redeemInvite(ctx context.Context, q *db.Queries, inv db.Invite, acc db.Account, now int64) error {
	n, err := q.RedeemInvite(ctx, db.RedeemInviteParams{RedeemedAt: &now, RedeemedBy: &acc.ID, ID: inv.ID, ExpiresAt: now})
	if err != nil {
		return err
	}
	if n != 1 {
		return apierr.Forbidden("invite_invalid", "the invite code was just used by someone else")
	}
	return nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
