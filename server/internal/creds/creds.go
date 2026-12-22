// Package creds hands out the forge OAuth tokens of the identities accounts have linked,
// refreshing (and persisting) them as needed, and asks the forge something with each of an
// account's identities, combining the answers (an account may link several users of one forge).
package creds

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/errs"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// ErrNoForgeIdentity marks the error for an account without any identity on a forge.
var ErrNoForgeIdentity = errors.New("no linked identity on the forge")

// Service hands out forge tokens.
type Service struct {
	Log        *slog.Logger
	Store      *store.Store
	Cfg        *config.Server
	Forges     forge.Registry
	Box        *secretbox.Box
	HTTPClient *http.Client // for token refreshes
	Now        func() time.Time
}

// Cred is a usable forge token of one linked identity.
type Cred struct {
	Token      string
	User       forge.User
	IdentityID int64
}

// Forge returns a configured forge by host.
func (s *Service) Forge(host string) (forge.Forge, error) {
	f, ok := s.Forges[strings.ToLower(host)]
	if !ok {
		var hosts []string
		for _, f := range s.Cfg.Forges {
			hosts = append(hosts, f.Host)
		}
		return nil, apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host).
			WithHint("Configured forges: %s", strings.Join(hosts, ", "))
	}
	return f, nil
}

// OAuthContext carries the HTTP client for OAuth requests.
func (s *Service) OAuthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, s.HTTPClient)
}

// ForgeTokens returns a valid OAuth token for every identity the account has linked on a forge,
// most recently used first.
//
// Identities whose token is missing or can't be refreshed are skipped, and err reports the first
// such problem, so err may be set alongside usable creds: callers use it as the explanation when
// the remaining identities aren't enough. With no creds, err is always set (ErrNoForgeIdentity
// when nothing is linked on the forge).
func (s *Service) ForgeTokens(ctx context.Context, accountID int64, forgeHost string) (creds []Cred, err error) {
	idents, err := s.Store.ListAccountForgeIdentities(ctx, db.ListAccountForgeIdentitiesParams{AccountID: accountID, Forge: forgeHost})
	if err != nil {
		return nil, err
	}
	if len(idents) == 0 {
		return nil, errs.Tag(apierr.Forbidden("no_forge_identity", "your account has no linked identity on %s", forgeHost).
			WithHint("Link one with: git pages link --forge %s", forgeHost), ErrNoForgeIdentity)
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
		return Cred{}, tokenMissing(ident)
	}
	tok := &oauth2.Token{AccessToken: access}
	if ident.TokenExpiry != nil {
		tok.Expiry = time.Unix(*ident.TokenExpiry, 0)
	}
	if tok.Expiry.IsZero() || tok.Expiry.After(s.Now().Add(time.Minute)) {
		return Cred{Token: access, User: user, IdentityID: ident.ID}, nil
	}
	refresh, err := s.Box.Open(ident.RefreshToken)
	if err != nil || refresh == "" {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "the token for %s expired", who).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	f, err := s.Forge(forgeHost)
	if err != nil {
		return Cred{}, err
	}
	tok.RefreshToken = refresh
	tok.Expiry = time.Unix(1, 0) // force a refresh; the library compares with its own clock
	newTok, err := f.OAuthConfig(s.Cfg.OAuthCallbackURL(forgeHost)).TokenSource(s.OAuthContext(ctx), tok).Token()
	if err != nil {
		return Cred{}, apierr.Unauthorized("forge_token_expired", "refreshing the token for %s failed: %v", who, err).
			WithHint("Log in again with: git pages login --forge %s", forgeHost)
	}
	p := db.UpdateIdentityTokensParams{
		AccessToken: s.Box.Seal(newTok.AccessToken), RefreshToken: s.Box.Seal(newTok.RefreshToken),
		UpdatedAt: s.Now().Unix(), ID: ident.ID, RefreshedFrom: ident.AccessToken,
	}
	if !newTok.Expiry.IsZero() {
		p.TokenExpiry = store.Ptr(newTok.Expiry.Unix())
	}
	stored, err := s.Store.UpdateIdentityTokens(ctx, p)
	if err != nil {
		return Cred{}, err
	}
	if stored == 0 {
		return s.replacedToken(ctx, ident)
	}
	return Cred{Token: newTok.AccessToken, User: user, IdentityID: ident.ID}, nil
}

// replacedToken returns the token that another login or refresh stored while ident's was refreshed. There
// is none when the account signed out everywhere meanwhile.
func (s *Service) replacedToken(ctx context.Context, ident db.ForgeIdentity) (Cred, error) {
	now, err := s.Store.GetIdentityByID(ctx, ident.ID)
	if err != nil && !store.IsNotFound(err) {
		return Cred{}, err
	}
	access, err := s.Box.Open(now.AccessToken)
	if err != nil {
		return Cred{}, err
	}
	if access == "" {
		return Cred{}, tokenMissing(ident)
	}
	return Cred{Token: access, User: forge.User{ID: now.ForgeUserID, Username: now.Username}, IdentityID: now.ID}, nil
}

func tokenMissing(ident db.ForgeIdentity) error {
	return apierr.Unauthorized("forge_token_missing", "no stored token for %s/%s", ident.Forge, ident.Username).
		WithHint("Log in again with: git pages login --forge %s", ident.Forge)
}
