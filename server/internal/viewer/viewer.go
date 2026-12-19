// Package viewer authenticates visitors of protected environments (spec 11.4): the guard in front
// of every site request, the central sign-in endpoints on the public_url host that the viewer UI
// calls, forge OAuth for viewers, and the host-bound sessions on site hosts.
//
// Viewers never get a forge-pages account. The central browser cookie on the public_url host holds
// password grants and forge sign-ins; a single-use code carries a grant to one site host, which
// sets its own host-only session cookie. Every grant records the policy key it was issued for and
// is only accepted while the environment still resolves to it.
package viewer

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access"
	"github.com/forge-pages/forge-pages/server/internal/access/throttle"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

// Cookie names, without the __Host- prefix used over HTTPS.
const (
	browserCookie = "fp_viewer"  // central, on the public_url host
	sessionCookie = "fp_session" // local grant, on a site host
	loginCookie   = "fp_login"   // binds a sign-in transaction to the browser, on a site host
)

// Lifetimes.
const (
	transactionTTL   = 10 * time.Minute
	codeTTL          = 60 * time.Second
	logoutTicketTTL  = 10 * time.Minute
	maxPendingLogins = 10_000
	// CheckTTL bounds how long forge access evidence is reused (spec 11.3).
	CheckTTL = 60 * time.Second
	// retryAfter is suggested when the forge can't be asked.
	retryAfter = "30"
)

// StatePrefix starts the OAuth state of viewer sign-ins, so the shared callback can tell them from
// CLI logins.
const StatePrefix = "v."

// TokenVerifier authenticates project tokens presented to sites.
type TokenVerifier interface {
	ProjectToken(ctx context.Context, secret string) (*db.DeployToken, error)
}

// Service is the viewer authentication service.
type Service struct {
	Store      *store.Store
	Cfg        *config.Server
	Access     *access.Service
	Forges     forge.Registry
	Box        *secretbox.Box
	HTTPClient *http.Client
	Tokens     TokenVerifier
	Limiter    *throttle.Limiter
	Log        *slog.Logger
	Now        func() time.Time

	checks *ttlcache.Cache[checkKey, bool]
}

type checkKey struct {
	forge, repo, user string
}

// New returns a viewer service.
func New(s Service) *Service {
	s.checks = ttlcache.New[checkKey, bool](CheckTTL, s.Now)
	if s.Limiter == nil {
		a := s.Cfg.Access.PasswordAttempts
		s.Limiter = throttle.New(a.PerIPAndPolicyPerMinute, a.PerIPPerMinute, s.Now)
	}
	return &s
}

// secure reports whether cookies get the Secure flag and the __Host- prefix: sites and the
// public_url share a scheme.
func (v *Service) secure() bool { return v.Cfg.PublicScheme() == "https" }

func (v *Service) cookieName(base string) string {
	if v.secure() {
		return "__Host-" + base
	}
	return base
}

func (v *Service) setCookie(w http.ResponseWriter, base, value string, maxAge time.Duration) {
	c := &http.Cookie{ //nolint:gosec // G124: Secure is set whenever sites are served over HTTPS
		Name: v.cookieName(base), Value: value, Path: "/", HttpOnly: true, Secure: v.secure(),
		SameSite: http.SameSiteLaxMode, MaxAge: int(maxAge.Seconds()),
	}
	if maxAge <= 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

var tokenValue = regexp.MustCompile(`^[a-z0-9_]{16,80}$`)

func (v *Service) cookie(r *http.Request, base string) (string, bool) {
	c, err := r.Cookie(v.cookieName(base))
	if err != nil || !tokenValue.MatchString(c.Value) {
		return "", false
	}
	return c.Value, true
}

var publicID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// newID returns a random public identifier and the hash stored for it.
func newID() (id, hash string) {
	id = secretbox.RandomID(16)
	return id, secretbox.Hash(id)
}

func (v *Service) maxGrantTTL() time.Duration {
	return max(v.Cfg.Access.Sessions.Password.D(), v.Cfg.Access.Sessions.OAuth.D())
}

// siteURL is the URL of a site host, with public_url's port under the base domain.
func (v *Service) siteURL(host string) string { return v.Cfg.SiteURL(host) }

// csrfToken derives the CSRF token of a central browser cookie.
func csrfToken(browserToken string) string {
	return secretbox.Hash("forge-pages viewer csrf\x00" + browserToken)
}

// setNoStore marks responses of authentication flows: never cached, never indexed, no referrer.
func setNoStore(h http.Header) {
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
}

// SetProtectedHeaders forces the headers of every response of a protected environment.
func SetProtectedHeaders(h http.Header) {
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
}

// ---- JSON plumbing of the central endpoints ----

type handlerFunc func(w http.ResponseWriter, r *http.Request) (any, error)

func (v *Service) json(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := h(w, r)
		if err != nil {
			v.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// retryable carries a Retry-After value with an error.
type retryable struct {
	err   *apierr.Error
	after time.Duration
}

func (e *retryable) Error() string { return e.err.Error() }
func (e *retryable) Unwrap() error { return e.err }

func (v *Service) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var rt *retryable
	if errors.As(err, &rt) {
		w.Header().Set("Retry-After", seconds(rt.after))
		err = rt.err
	}
	e, ok := apierr.As(err)
	if !ok {
		if errors.Is(err, context.Canceled) {
			return
		}
		v.Log.Error("viewer request failed", "path", r.URL.Path, "err", err)
		e = &apierr.Error{Status: http.StatusInternalServerError, Code: "internal", Message: "internal server error"}
	}
	if e.Status == http.StatusServiceUnavailable && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	writeJSON(w, e.Status, apitypes.ErrorResponse{Error: e})
}

func seconds(d time.Duration) string {
	s := int((d + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return itoa(s)
}

func itoa(n int) string {
	b := []byte{}
	for n > 0 || len(b) == 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func decode(r *http.Request, out any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return apierr.BadRequest("invalid_request", "invalid JSON body")
	}
	return nil
}

// requireBrowser returns the central cookie of a state-changing request after checking its CSRF
// token: the custom header can only come from the viewer UI's own origin.
func (v *Service) requireBrowser(r *http.Request) (string, error) {
	token, ok := v.cookie(r, browserCookie)
	csrf := r.Header.Get(apitypes.ViewerCSRFHeader)
	site := r.Header.Get("Sec-Fetch-Site")
	if !ok || csrf == "" || subtle.ConstantTimeCompare([]byte(csrf), []byte(csrfToken(token))) != 1 ||
		(site != "" && site != "same-origin") {
		return "", apierr.Forbidden("csrf_failed", "the request didn't come from the sign-in page").
			WithHint("Reload the page and try again.")
	}
	return token, nil
}

// ensureBrowser returns the central cookie, setting a new one if there is none. A database row
// exists only once the browser holds a grant.
func (v *Service) ensureBrowser(w http.ResponseWriter, r *http.Request) string {
	if token, ok := v.cookie(r, browserCookie); ok {
		return token
	}
	token := secretbox.NewToken("fpvb_")
	v.setCookie(w, browserCookie, token, v.maxGrantTTL())
	return token
}

// browserRow returns the stored central browser of a cookie; ok is false while it holds no grant.
func (v *Service) browserRow(ctx context.Context, token string) (db.ViewerBrowser, bool, error) {
	b, err := v.Store.GetViewerBrowserByHash(ctx, db.GetViewerBrowserByHashParams{TokenHash: secretbox.Hash(token), Now: v.Now().Unix()})
	if store.IsNotFound(err) {
		return b, false, nil
	}
	return b, err == nil, err
}

func (v *Service) storeBrowser(ctx context.Context, q *db.Queries, token string) (db.ViewerBrowser, error) {
	now := v.Now()
	return q.UpsertViewerBrowser(ctx, db.UpsertViewerBrowserParams{
		TokenHash: secretbox.Hash(token), CreatedAt: now.Unix(), ExpiresAt: now.Add(v.maxGrantTTL()).Unix(),
	})
}

// forgeName is a forge type's display name.
func forgeName(typ string) string {
	switch typ {
	case config.ForgeGitHub:
		return "GitHub"
	case config.ForgeGitLab:
		return "GitLab"
	case config.ForgeForgejo:
		return "Forgejo"
	case config.ForgeGitea:
		return "Gitea"
	}
	return "the forge"
}

func (v *Service) forgeConfig(host string) (config.Forge, bool) {
	for _, f := range v.Cfg.Forges {
		if strings.EqualFold(f.Host, host) {
			return f, true
		}
	}
	return config.Forge{}, false
}

// GC removes expired viewer state.
func (v *Service) GC(ctx context.Context) {
	now := v.Now().Unix()
	total := int64(0)
	for _, del := range []func(context.Context, int64) (int64, error){
		v.Store.DeleteExpiredViewerTransactions, v.Store.DeleteExpiredViewerLogoutTickets,
		v.Store.DeleteExpiredViewerSessions, v.Store.DeleteExpiredViewerPasswordGrants,
		v.Store.DeleteExpiredViewerIdentities, v.Store.DeleteExpiredViewerBrowsers,
	} {
		n, err := del(ctx, now)
		if err != nil {
			v.Log.Error("gc: removing expired viewer state", "err", err)
			return
		}
		total += n
	}
	if total > 0 {
		v.Log.Debug("gc: expired viewer state removed", "rows", total)
	}
}
