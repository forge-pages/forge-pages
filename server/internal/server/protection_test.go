package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// browser is a cookie-keeping client that reaches site hosts under the base domain through the
// test server, so host-only cookies behave as in a real browser.
type browser struct {
	e    *env
	c    *http.Client
	csrf string
}

func (e *env) browser() *browser {
	jar, _ := cookiejar.New(nil)
	server := strings.TrimPrefix(e.url, "http://")
	dialer := &net.Dialer{}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".pages.localhost") {
				addr = server
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	e.t.Cleanup(tr.CloseIdleConnections)
	return &browser{e: e, c: &http.Client{
		Jar: jar, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type page struct {
	status int
	header http.Header
	body   string
	url    *url.URL
}

func (p page) location() string {
	loc, err := p.url.Parse(p.header.Get("Location"))
	if err != nil {
		return ""
	}
	return loc.String()
}

func (b *browser) do(method, rawURL string, body any, header map[string]string) page {
	b.e.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, err := http.NewRequest(method, rawURL, rd)
	if err != nil {
		b.e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := b.c.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return page{status: resp.StatusCode, header: resp.Header, body: string(raw), url: req.URL}
}

var navigation = map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document", "Accept": "text/html"}

// open navigates to a URL like a browser's address bar.
func (b *browser) open(rawURL string) page {
	b.e.t.Helper()
	return b.do(http.MethodGet, rawURL, nil, navigation)
}

// api calls a central viewer endpoint.
func (b *browser) api(method, path string, in, out any) *apiError {
	b.e.t.Helper()
	h := map[string]string{"Sec-Fetch-Site": "same-origin"}
	if method != http.MethodGet {
		h[apitypes.ViewerCSRFHeader] = b.csrf
		if in == nil {
			in = struct{}{}
		}
	}
	p := b.do(method, b.e.url+path, in, h)
	if p.header.Get("Cache-Control") != "private, no-store" {
		b.e.t.Fatalf("%s %s: Cache-Control %q", method, path, p.header.Get("Cache-Control"))
	}
	if p.status >= 400 {
		var w struct {
			Error *apiError `json:"error"`
		}
		if json.Unmarshal([]byte(p.body), &w) != nil || w.Error == nil {
			b.e.t.Fatalf("%s %s: HTTP %d: %s", method, path, p.status, p.body)
		}
		w.Error.Status = p.status
		return w.Error
	}
	if out != nil {
		if err := json.Unmarshal([]byte(p.body), out); err != nil {
			b.e.t.Fatalf("%s %s: %v: %s", method, path, err, p.body)
		}
	}
	return nil
}

func (b *browser) session() apitypes.ViewerSession {
	b.e.t.Helper()
	var s apitypes.ViewerSession
	b.e.must(b.api(http.MethodGet, apitypes.ViewerSessionPath, nil, &s))
	b.csrf = s.CSRFToken
	return s
}

var txParam = regexp.MustCompile(`[?&]tx=([0-9a-f]{32})`)

// startLogin opens a protected page and returns the sign-in transaction it redirects to.
func (b *browser) startLogin(host, path string) string {
	b.e.t.Helper()
	p := b.open(b.e.siteURL(host) + path)
	wantProtected(b.e.t, p)
	loc := p.location()
	if p.status != http.StatusFound || !strings.HasPrefix(loc, b.e.url+apitypes.ViewerUIPath+"?tx=") {
		b.e.t.Fatalf("%s%s: want a redirect to the sign-in page, got %d %q", host, path, p.status, loc)
	}
	b.session()
	return txParam.FindStringSubmatch(loc)[1]
}

// redeem follows a ViewerRedirect to the site and back to the original page.
func (b *browser) redeem(redirect string) page {
	b.e.t.Helper()
	p := b.open(redirect)
	if p.status != http.StatusSeeOther {
		b.e.t.Fatalf("redeeming: %d %s", p.status, p.body)
	}
	return b.open(p.location())
}

func (b *browser) passwordSignIn(host, path, password string) page {
	b.e.t.Helper()
	tx := b.startLogin(host, path)
	var r apitypes.ViewerRedirect
	b.e.must(b.api(http.MethodPost, apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: password}, &r))
	return b.redeem(r.RedirectURL)
}

var approveReq = regexp.MustCompile(`approve\?req=([0-9a-f]+)`)

// forgeSignIn runs the viewer OAuth flow as a fake-forge user and returns the transaction.
func (b *browser) forgeSignIn(tx, user string, switchAccount bool) {
	b.e.t.Helper()
	var start apitypes.ViewerOAuthStart
	b.e.must(b.api(http.MethodPost, apitypes.ViewerOAuthPath(tx), apitypes.ViewerOAuthStartRequest{SwitchAccount: switchAccount}, &start))
	p := b.open(start.AuthorizeURL)
	m := approveReq.FindStringSubmatch(p.body)
	if m == nil {
		b.e.t.Fatalf("authorize page: %d %s", p.status, p.body)
	}
	p = b.open(b.e.ffURL + "/login/oauth/approve?req=" + m[1] + "&user=" + user)
	if p.status != http.StatusFound {
		b.e.t.Fatalf("approve: %d %s", p.status, p.body)
	}
	p = b.open(p.location()) // the shared callback
	loc := p.location()
	if p.status != http.StatusSeeOther || loc != b.e.url+apitypes.ViewerUIPath+"?tx="+tx {
		b.e.t.Fatalf("callback: %d %q", p.status, loc)
	}
}

func (b *browser) complete(tx string) (apitypes.ViewerRedirect, *apiError) {
	var r apitypes.ViewerRedirect
	err := b.api(http.MethodPost, apitypes.ViewerCompletePath(tx), nil, &r)
	return r, err
}

func wantProtected(t *testing.T, p page) {
	t.Helper()
	if p.header.Get("Cache-Control") != "private, no-store" || p.header.Get("X-Robots-Tag") != "noindex, nofollow, noarchive" {
		t.Fatalf("protected response headers: %v", p.header)
	}
}

func (e *env) putAccess(session, path string, u apitypes.AccessUpdate) apitypes.AccessResult {
	e.t.Helper()
	var res apitypes.AccessResult
	e.must(e.call(http.MethodPut, path, session, u, &res))
	return res
}

func protectedSetup(t *testing.T) (*env, string) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	cfg := repoconfig.Repo{Headers: []repoconfig.HeaderRule{{For: "/*", Set: map[string]string{"Cache-Control": "public, max-age=600", "X-Robots-Tag": "all"}}}}
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "home", "a/index.html": "page a"})
	e.mustDeploy(e.mint("acme/docs", pr(3)), apitypes.DeployRequest{}, site{"index.html": "pr3"})
	e.mustDeploy(e.mint("acme/docs", pr(4)), apitypes.DeployRequest{}, site{"index.html": "pr4"})
	return e, alice
}

var threeWords = regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+$`)

func TestProtectionPassword(t *testing.T) {
	e, alice := protectedSetup(t)
	var acc apitypes.ProjectAccess
	e.must(e.call("GET", projectAccessPath("docs"), alice, nil, &acc))
	if acc.Production.Effective != "public" || acc.Production.Source != "server" || acc.Production.Configured != "inherit" {
		t.Fatalf("default production access: %+v", acc.Production)
	}
	res := e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", GeneratePassword: true})
	pw := res.GeneratedPassword
	if !threeWords.MatchString(pw) || res.Access.Effective != "password" || res.Access.Source != "project" {
		t.Fatalf("generated: %q %+v", pw, res.Access)
	}
	// The generated password is shown once and never read back.
	var proj map[string]any
	e.must(e.call("GET", "/api/v1/projects/docs", alice, nil, &proj))
	if raw, _ := json.Marshal(proj); bytes.Contains(raw, []byte(pw)) || !bytes.Contains(raw, []byte(`"production_access"`)) {
		t.Fatalf("project view: %s", raw)
	}

	// Non-navigation requests get 401, never the HTML login.
	b := e.browser()
	p := b.do("GET", e.siteURL(docs)+"/", nil, map[string]string{"Accept": "*/*"})
	if p.status != 401 || !strings.Contains(p.header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("asset request: %d %v", p.status, p.header)
	}
	wantProtected(t, p)
	// Previews keep the server default.
	if p := b.open(e.siteURL("pr-3."+docs) + "/"); p.status != 200 || p.body != "pr3" {
		t.Fatalf("public preview: %d %q", p.status, p.body)
	}

	tx := b.startLogin(docs, "/a/?x=1")
	var info apitypes.ViewerTransaction
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if info.Mode != "password" || info.AutoContinue || info.Host != docs {
		t.Fatalf("transaction: %+v", info)
	}
	// State changes need the CSRF token.
	saved := b.csrf
	b.csrf = "nope"
	e.wantErr(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: pw}, nil), 403, "csrf_failed")
	b.csrf = saved
	e.wantErr(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: "wrong-password"}, nil), 401, "invalid_password")
	_, err := b.complete(tx)
	e.wantErr(err, 401, "password_required")
	var r apitypes.ViewerRedirect
	e.must(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: pw}, &r))
	if !strings.HasPrefix(r.RedirectURL, e.siteURL(docs)+apitypes.SiteAuthPath+"?code=") {
		t.Fatalf("redirect %q", r.RedirectURL)
	}
	// Another browser can't redeem the code: it is bound to the browser that started the sign-in.
	other := e.browser()
	if p := other.open(r.RedirectURL); p.status != 400 {
		t.Fatalf("foreign redemption: %d", p.status)
	}
	// The other browser's attempt consumed the code and ended the sign-in; start again.
	e.wantErr(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, nil), 404, "transaction_not_found")
	tx = b.startLogin(docs, "/a/?x=1")
	e.must(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: pw}, &r))
	p = b.open(r.RedirectURL)
	if p.status != 303 || p.header.Get("Location") != "/a/?x=1" {
		t.Fatalf("redeem: %d %q", p.status, p.header.Get("Location"))
	}
	if p := b.open(r.RedirectURL); p.status != 400 {
		t.Fatalf("replay: %d", p.status)
	}
	p = b.open(e.siteURL(docs) + "/a/?x=1")
	if p.status != 200 || p.body != "page a" {
		t.Fatalf("after sign-in: %d %q", p.status, p.body)
	}
	wantProtected(t, p) // repo headers can't override these
	if p := b.do("GET", e.siteURL(docs)+"/missing", nil, nil); p.status != 404 {
		t.Fatalf("404: %d", p.status)
	} else {
		wantProtected(t, p)
	}
	// An invalid bearer is 401 even with a valid session cookie.
	if p := b.do("GET", e.siteURL(docs)+"/", nil, map[string]string{"Authorization": "Bearer fp_nope"}); p.status != 401 {
		t.Fatalf("invalid bearer with cookie: %d", p.status)
	}

	// A second sign-in to the same policy (here: after the local session is gone) reuses the
	// central grant.
	site, _ := url.Parse(e.siteURL(docs))
	b.c.Jar.SetCookies(site, []*http.Cookie{{Name: "fp_session", Value: "", Path: "/", MaxAge: -1}})
	tx = b.startLogin(docs, "/a/")
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if !info.PasswordGranted || !info.AutoContinue {
		t.Fatalf("granted transaction: %+v", info)
	}

	// Rotation revokes every grant of the old password.
	pw2 := e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", GeneratePassword: true}).GeneratedPassword
	if pw2 == pw {
		t.Fatal("rotation kept the password")
	}
	if p := b.open(e.siteURL(docs) + "/"); p.status != 302 {
		t.Fatalf("after rotation: %d", p.status)
	}
	if p := b.passwordSignIn(docs, "/", pw2); p.status != 200 || p.body != "home" {
		t.Fatalf("sign-in with the new password: %d %q", p.status, p.body)
	}

	// Switching to public serves everyone again, with the public cache headers.
	e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "inherit"})
	if p := e.browser().open(e.siteURL(docs) + "/"); p.status != 200 || p.header.Get("Cache-Control") != "public, max-age=600" {
		t.Fatalf("public again: %d %v", p.status, p.header)
	}
}

func TestProtectionPasswordThrottle(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "correct horse"})
	b := e.browser()
	tx := b.startLogin(docs, "/")
	for range 5 {
		e.wantErr(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: "wrong-guess"}, nil), 401, "invalid_password")
	}
	p := b.do("POST", e.url+apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: "correct horse"},
		map[string]string{apitypes.ViewerCSRFHeader: b.csrf})
	if p.status != 429 || p.header.Get("Retry-After") == "" {
		t.Fatalf("throttled: %d %v %s", p.status, p.header, p.body)
	}
	e.clock.Advance(61 * time.Second)
	e.must(b.api("POST", apitypes.ViewerPasswordPath(tx), apitypes.ViewerPasswordRequest{Password: "correct horse"}, nil))
}

// Reloading a protected page keeps at most five pending sign-ins per browser and host, and one
// client can't start sign-ins without bound.
func TestProtectionSignInStarts(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "correct horse"})
	b := e.browser()
	var txs []string
	for range 6 {
		txs = append(txs, b.startLogin(docs, "/"))
	}
	e.wantErr(b.api("GET", apitypes.ViewerTransactionPath(txs[0]), nil, nil), 404, "transaction_not_found")
	for _, tx := range txs[1:] {
		e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, nil))
	}
	for range 60 - len(txs) {
		e.browser().startLogin(docs, "/")
	}
	p := e.browser().open(e.siteURL(docs) + "/")
	if p.status != http.StatusTooManyRequests || p.header.Get("Retry-After") == "" {
		t.Fatalf("61st sign-in in a minute: %d %v", p.status, p.header)
	}
	wantProtected(t, p)
	e.clock.Advance(61 * time.Second)
	e.browser().startLogin(docs, "/")
}

func TestProtectionPrivate(t *testing.T) {
	e, alice := protectedSetup(t)
	var users []map[string]any
	e.must(e.call("GET", "/api/v1/users", alice, nil, &users))
	accounts := len(users)
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "private"})

	// carol has explicit read access on acme/docs.
	carol := e.browser()
	tx := carol.startLogin("pr-3."+docs, "/")
	var info apitypes.ViewerTransaction
	e.must(carol.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if info.Mode != "private" || !info.LoginAvailable || info.Forge == nil || info.Forge.Host != "fakeforge" || info.AutoContinue {
		t.Fatalf("transaction: %+v", info)
	}
	_, err := carol.complete(tx)
	e.wantErr(err, 401, "login_required")
	carol.forgeSignIn(tx, "carol", false)
	e.must(carol.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if !info.AutoContinue || info.SignedInAs == nil || info.SignedInAs.Username != "carol" {
		t.Fatalf("after forge sign-in: %+v", info)
	}
	r, err := carol.complete(tx)
	e.must(err)
	if p := carol.redeem(r.RedirectURL); p.status != 200 || p.body != "pr3" {
		t.Fatalf("carol: %d %q", p.status, p.body)
	}
	wantProtected(t, carol.open(e.siteURL("pr-3."+docs)+"/"))
	// Another preview reuses the central sign-in without a prompt.
	tx4 := carol.startLogin("pr-4."+docs, "/")
	r, err = carol.complete(tx4)
	e.must(err)
	if p := carol.redeem(r.RedirectURL); p.status != 200 || p.body != "pr4" {
		t.Fatalf("carol pr-4: %d %q", p.status, p.body)
	}

	// dave sees the public repository only through its visibility: denied, without repo details.
	dave := e.browser()
	tx = dave.startLogin("pr-3."+docs, "/")
	dave.forgeSignIn(tx, "dave", false)
	_, err = dave.complete(tx)
	e.wantErr(err, 403, "access_denied")
	if strings.Contains(err.Message, "acme") {
		t.Fatalf("denial discloses the repository: %v", err)
	}
	// Switching accounts forgets dave and signs in as carol.
	dave.forgeSignIn(tx, "carol", true)
	_, err = dave.complete(tx)
	e.must(err)

	// Viewer sign-ins never create accounts.
	e.must(e.call("GET", "/api/v1/users", alice, nil, &users))
	if len(users) != accounts {
		t.Fatalf("viewer sign-in created accounts: %d → %d", accounts, len(users))
	}

	// Losing access on the forge applies within the cache TTL.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				delete(s.Repos[i].Permissions, "carol")
			}
		}
	})
	if p := carol.open(e.siteURL("pr-3."+docs) + "/"); p.status != 200 {
		t.Fatalf("cached: %d", p.status)
	}
	e.clock.Advance(61 * time.Second)
	p := carol.open(e.siteURL("pr-3."+docs) + "/")
	if p.status != 403 || strings.Contains(p.body, "acme") || !strings.Contains(p.body, `href="`+apitypes.SiteLogoutPath+`"`) {
		t.Fatalf("revoked: %d %s", p.status, p.body)
	}
	wantProtected(t, p)

	// A forge outage after the cache expires is 503, never stale authorization.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["carol"] = "read"
			}
		}
	})
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v3/repositories/") {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		e.ff.ServeHTTP(w, r)
	})
	e.clock.Advance(61 * time.Second)
	p = carol.open(e.siteURL("pr-3."+docs) + "/")
	if p.status != 503 || p.header.Get("Retry-After") == "" {
		t.Fatalf("forge outage: %d %v", p.status, p.header)
	}
	// The sign-in is fine: the page retries the same page instead of offering another account.
	if !strings.Contains(p.body, `href="/"`) || !strings.Contains(p.body, "Try again") || strings.Contains(p.body, apitypes.SiteLogoutPath) {
		t.Fatalf("outage page: %s", p.body)
	}
	if p := carol.open(e.siteURL("pr-3."+docs) + "/a/?x=1"); !strings.Contains(p.body, `href="/a/?x=1"`) {
		t.Fatalf("outage page for a deep link: %s", p.body)
	}
	wantProtected(t, p)
	e.forge.h = e.ff
	if p := carol.open(e.siteURL("pr-3."+docs) + "/"); p.status != 200 {
		t.Fatalf("forge back: %d", p.status)
	}

	// A revoked OAuth grant means signing in again.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["carol"] = "read"
			}
		}
	})
	e.ff.RevokeTokens("carol")
	e.clock.Advance(61 * time.Second)
	if p := carol.open(e.siteURL("pr-3."+docs) + "/"); p.status != 302 {
		t.Fatalf("revoked token: %d", p.status)
	}
}

func TestProtectionLogout(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "private"})
	b := e.browser()
	tx := b.startLogin("pr-3."+docs, "/")
	b.forgeSignIn(tx, "carol", false)
	r, err := b.complete(tx)
	e.must(err)
	b.redeem(r.RedirectURL)

	p := b.open(e.siteURL("pr-3."+docs) + apitypes.SiteLogoutPath)
	ticket := strings.TrimPrefix(p.location(), e.url+apitypes.ViewerLogoutUIPath+"?ticket=")
	if p.status != 302 || len(ticket) != 32 {
		t.Fatalf("site logout: %d %q", p.status, p.location())
	}
	b.session()
	var info apitypes.ViewerLogoutInfo
	e.must(b.api("GET", apitypes.ViewerLogoutTicketPath(ticket), nil, &info))
	if info.Host != "pr-3."+docs || info.Mode != "private" {
		t.Fatalf("logout info: %+v", info)
	}
	e.wantErr(e.browser().api("GET", apitypes.ViewerLogoutTicketPath(ticket), nil, nil), 404, "logout_ticket_not_found")
	e.must(b.api("POST", apitypes.ViewerLogoutPath, apitypes.ViewerLogoutRequest{Ticket: ticket, Scope: "policy"}, &r))
	if r.RedirectURL != e.siteURL("pr-3."+docs)+"/" {
		t.Fatalf("logout redirect %q", r.RedirectURL)
	}
	// Signed out of the policy, the viewer chooses the account again before automatic sign-in.
	tx = b.startLogin("pr-3."+docs, "/")
	var tinfo apitypes.ViewerTransaction
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &tinfo))
	if tinfo.AutoContinue || tinfo.SignedInAs == nil {
		t.Fatalf("after policy logout: %+v", tinfo)
	}
	_, err = b.complete(tx) // "Continue as carol"
	e.must(err)
	e.must(b.api("POST", apitypes.ViewerLogoutPath, apitypes.ViewerLogoutRequest{Scope: "all"}, nil))
	s := b.session()
	if len(s.Identities) != 0 {
		t.Fatalf("identities after logout: %+v", s.Identities)
	}
}

func TestProtectionBearer(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "private"})
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "previews only"})
	token := func(body map[string]any) string {
		var tok apitypes.ProjectToken
		e.must(e.call("POST", "/api/v1/projects/docs/tokens", alice, body, &tok))
		return tok.Token
	}
	pr3 := token(map[string]any{"scopes": []string{"preview:read"}, "preview": 3})
	prod := token(map[string]any{"scopes": []string{"production:read"}})
	deployOnly := token(map[string]any{})
	get := func(host, tok string) int {
		b := e.browser()
		return b.do("GET", e.siteURL(host)+"/", nil, map[string]string{"Authorization": "Bearer " + tok}).status
	}
	for _, tt := range []struct {
		host, token string
		want        int
	}{
		{"pr-3." + docs, pr3, 200},
		{"pr-4." + docs, pr3, 403},
		{docs, pr3, 403},
		{docs, prod, 200},
		{"pr-3." + docs, prod, 403},
		{docs, deployOnly, 403},
		{docs, "fp_invalid", 401},
		{docs, "", 401},
	} {
		if got := get(tt.host, tt.token); got != tt.want {
			t.Errorf("%s with %.8s…: %d, want %d", tt.host, tt.token, got, tt.want)
		}
	}
	// Explicit values are never widened to the defaults: only omitted fields mean "default scopes"
	// and "not bound to a PR". The removed production flag is rejected in any form.
	for _, tt := range []struct {
		body string
		code string
	}{
		{`{"allow_production": true}`, "obsolete_production_flag"},
		{`{"allow_production": false}`, "obsolete_production_flag"},
		{`{"allow_production": null}`, "obsolete_production_flag"},
		{`{"scopes": null}`, "invalid_scope"},
		{`{"scopes": []}`, "invalid_scope"},
		{`{"scopes": "preview:read"}`, "invalid_scope"},
		{`{"scopes": ["preview:read", "admin"]}`, "invalid_scope"},
		{`{"scopes": ["preview:read"], "preview": 0}`, "invalid_preview"},
		{`{"scopes": ["preview:read"], "preview": null}`, "invalid_preview"},
		{`{"scopes": ["preview:read"], "preview": -3}`, "invalid_preview"},
		{`{"scopes": ["preview:read"], "preview": "3"}`, "invalid_preview"},
		{`{"scopes": ["preview:read"], "preview": 1.5}`, "invalid_preview"},
		{`{"preview": 3, "scopes": ["production:read"]}`, "invalid_token_scopes"},
	} {
		req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/projects/docs/tokens", strings.NewReader(tt.body))
		req.Header.Set("Authorization", "Bearer "+alice)
		req.Header.Set("Content-Type", "application/json")
		if err := e.send(req, nil); err == nil || err.Status != 400 || err.Code != tt.code {
			t.Errorf("%s: %v, want 400 %s", tt.body, err, tt.code)
		}
	}
	var def apitypes.ProjectToken
	e.must(e.call("POST", "/api/v1/projects/docs/tokens", alice, apitypes.TokenCreateRequest{}, &def))
	if len(def.Scopes) != 1 || def.Scopes[0] != "preview:deploy" || def.Preview != nil {
		t.Fatalf("omitted fields: %+v", def)
	}
	e.wantErr(e.call("POST", "/api/v1/projects/docs/tokens", alice, map[string]any{"scopes": []string{"production:read"}, "preview": 3}, nil), 400, "invalid_token_scopes")
	// Read tokens can't deploy.
	_, err := e.deploy(pr3, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 3}, site{"index.html": "x"})
	e.wantErr(err, 403, "scope_missing")

	// Site reads reuse the verified owner for one minute, even across a transfer.
	e.ff.UpdateState(func(st *fakeforge.State) {
		st.Orgs = append(st.Orgs, fakeforge.Org{ID: 102, Login: "globex", Owners: []string{"carol"}})
		for i := range st.Repos {
			if st.Repos[i].Name == "docs" {
				st.Repos[i].Owner = "globex"
			}
		}
	})
	if got := get(docs, prod); got != 200 {
		t.Fatalf("cached owner after transfer: %d", got)
	}
	e.clock.Advance(61 * time.Second)
	if got := get(docs, prod); got != 403 {
		t.Fatalf("transferred token after cache expiry: %d", got)
	}
}

func TestAccessAPI(t *testing.T) {
	e, alice := protectedSetup(t)
	var inv struct{ Code string }
	session := map[string]string{}
	for _, u := range []string{"bob", "carol"} {
		e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	prodPath := projectProductionAccessPath("docs")
	e.must(e.call("GET", projectAccessPath("docs"), session["carol"], nil, nil))
	e.wantErr(e.call("PUT", prodPath, session["carol"], apitypes.AccessUpdate{Mode: "private"}, nil), 403, "forbidden")
	e.wantErr(e.call("PUT", prodPath, session["bob"], apitypes.AccessUpdate{Mode: "private"}, nil), 403, "forbidden")
	e.wantErr(e.call("PUT", projectPreviewAccessPath("docs", 3), session["carol"], apitypes.AccessUpdate{Mode: "private"}, nil), 403, "forbidden")
	e.wantErr(e.call("PUT", prodPath, e.mint("acme/docs", main), apitypes.AccessUpdate{Mode: "private"}, nil), 403, "session_required")
	for _, tt := range []struct {
		u    apitypes.AccessUpdate
		code string
	}{
		{apitypes.AccessUpdate{Mode: "secret"}, "invalid_access_mode"},
		{apitypes.AccessUpdate{Mode: "password"}, "password_required"},
		{apitypes.AccessUpdate{Mode: "password", Password: "short"}, "password_too_short"},
		{apitypes.AccessUpdate{Mode: "password", Password: "long enough", GeneratePassword: true}, "conflicting_password_sources"},
		{apitypes.AccessUpdate{Mode: "private", Password: "long enough"}, "password_not_allowed"},
	} {
		e.wantErr(e.call("PUT", prodPath, alice, tt.u, nil), 400, tt.code)
	}

	// Writers can protect a PR before it deploys: the override is pending until the first deploy.
	var res apitypes.AccessResult
	e.must(e.call("PUT", projectPreviewAccessPath("docs", 7), session["bob"], apitypes.AccessUpdate{Mode: "private"}, &res))
	if !res.Access.Pending || res.Access.Source != "preview" || res.Access.Effective != "private" {
		t.Fatalf("pending override: %+v", res.Access)
	}
	deployed := e.mustDeploy(e.mint("acme/docs", pr(7)), apitypes.DeployRequest{}, site{"index.html": "pr7"})
	if deployed.Access != "private" {
		t.Fatalf("deploy result access %q", deployed.Access)
	}
	var pa apitypes.PreviewAccess
	e.must(e.call("GET", projectPreviewAccessPath("docs", 7), session["carol"], nil, &pa))
	if pa.Pending || pa.Effective != "private" || pa.Number != 7 {
		t.Fatalf("after deploy: %+v", pa)
	}
	if code, _ := e.body("pr-7."+docs, "/"); code != 401 {
		t.Fatalf("protected first deploy: %d", code)
	}
	var previews []apitypes.Preview
	e.must(e.call("GET", "/api/v1/projects/docs/previews", alice, nil, &previews))
	for _, p := range previews {
		if p.Access == nil || (p.Number == 7) != (p.Access.Effective == "private") {
			t.Fatalf("preview %d access %+v", p.Number, p.Access)
		}
	}

	// A pending override expires with the preview TTL unless the PR deploys.
	e.must(e.call("PUT", projectPreviewAccessPath("docs", 8), session["bob"], apitypes.AccessUpdate{Mode: "password", GeneratePassword: true}, nil))
	e.clock.Advance(e.cfg.Previews.TTL.D() + time.Hour)
	e.srv.Access.GC(context.Background())
	var acc apitypes.ProjectAccess
	e.must(e.call("GET", projectAccessPath("docs"), alice, nil, &acc))
	e.must(e.call("GET", "/api/v1/projects/docs/previews", alice, nil, &previews))
	for _, o := range previews {
		if o.Number == 8 {
			t.Fatalf("expired pending override kept: %+v", o)
		}
	}
	// Deleting a preview deletes its override.
	e.must(e.call("DELETE", "/api/v1/projects/docs/previews/7", alice, nil, nil))
	e.must(e.call("GET", projectPreviewAccessPath("docs", 7), alice, nil, &pa))
	if pa.Configured != "inherit" {
		t.Fatalf("override survived deletion: %+v", pa)
	}
}

func TestRegisterProject(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	var res apitypes.ProjectWriteResult
	e.must(e.call("POST", apitypes.ProjectsPath, alice, apitypes.ProjectCreateRequest{
		Repo: "fakeforge/acme/spa", ProductionBranch: "trunk",
		ProductionAccess: &apitypes.AccessUpdate{Mode: "password", GeneratePassword: true},
		PreviewAccess:    &apitypes.AccessUpdate{Mode: "private"},
	}, &res))
	if res.Name != "spa" || res.ProductionBranch != "trunk" || !threeWords.MatchString(res.ProductionPassword) ||
		res.ProductionAccess == nil || res.ProductionAccess.Effective != "password" || res.PreviewAccess.Effective != "private" {
		t.Fatalf("registered: %+v", res)
	}
	e.wantErr(e.call("POST", apitypes.ProjectsPath, alice, apitypes.ProjectCreateRequest{Repo: "fakeforge/acme/spa"}, nil), 409, "project_exists")
	e.wantErr(e.call("POST", apitypes.ProjectsPath, alice, apitypes.ProjectCreateRequest{Repo: "fakeforge/bob/notes"}, nil), 404, "project_not_found")
	// The first upload is protected from the start.
	e.mustDeploy(e.mint("acme/spa", "refs/heads/trunk"), apitypes.DeployRequest{}, site{"index.html": "spa"})
	if code, _ := e.body(spa, "/"); code != 401 {
		t.Fatalf("first upload: %d", code)
	}
	// PATCH changes access and returns generated passwords once.
	res = apitypes.ProjectWriteResult{}
	e.must(e.call("PATCH", "/api/v1/projects/spa", alice, apitypes.ProjectPatch{PreviewAccess: &apitypes.AccessUpdate{Mode: "password", GeneratePassword: true}}, &res))
	if !threeWords.MatchString(res.PreviewPassword) || res.ProductionPassword != "" {
		t.Fatalf("patch: %+v", res)
	}
}

// A PR that gets its own override leaves the shared preview policy: only its own sessions end. Its
// siblings and the shared central password grant stay; rotating the shared policy ends them all.
func TestProtectionSiblingPreviews(t *testing.T) {
	e, alice := protectedSetup(t)
	e.mustDeploy(e.mint("acme/docs", pr(5)), apitypes.DeployRequest{}, site{"index.html": "pr5"})
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "shared secret"})
	b := e.browser()
	if p := b.passwordSignIn("pr-3."+docs, "/", "shared secret"); p.status != 200 || p.body != "pr3" {
		t.Fatalf("pr-3: %d %q", p.status, p.body)
	}
	tx := b.startLogin("pr-4."+docs, "/")
	r, err := b.complete(tx) // the shared central grant covers pr-4
	e.must(err)
	if p := b.redeem(r.RedirectURL); p.status != 200 || p.body != "pr4" {
		t.Fatalf("pr-4: %d %q", p.status, p.body)
	}
	status := func(n int) int { return b.open(e.siteURL(fmt.Sprintf("pr-%d.%s", n, docs)) + "/").status }

	// PR 3 gets its own policy: pr-3 needs signing in again, pr-4 keeps its session.
	e.putAccess(alice, projectPreviewAccessPath("docs", 3), apitypes.AccessUpdate{Mode: "password", Password: "pr3 secret"})
	if got := status(3); got != 302 {
		t.Fatalf("pr-3 after its own override: %d", got)
	}
	if got := status(4); got != 200 {
		t.Fatalf("sibling pr-4 lost its session: %d", got)
	}
	// The shared grant still signs in to pr-5 without a prompt.
	tx = b.startLogin("pr-5."+docs, "/")
	var info apitypes.ViewerTransaction
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if !info.PasswordGranted || !info.AutoContinue {
		t.Fatalf("shared grant discarded: %+v", info)
	}
	r, err = b.complete(tx)
	e.must(err)
	b.redeem(r.RedirectURL)

	// Back to inheritance: PR 3's own grants end and the shared grant applies again.
	if p := b.passwordSignIn("pr-3."+docs, "/", "pr3 secret"); p.status != 200 {
		t.Fatalf("pr-3 with its own password: %d", p.status)
	}
	e.putAccess(alice, projectPreviewAccessPath("docs", 3), apitypes.AccessUpdate{Mode: "inherit"})
	if got := status(3); got != 302 {
		t.Fatalf("pr-3 after reset: %d", got)
	}
	tx = b.startLogin("pr-3."+docs, "/")
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if !info.PasswordGranted {
		t.Fatalf("pr-3 after reset doesn't use the shared grant: %+v", info)
	}
	if got := status(4); got != 200 {
		t.Fatalf("sibling pr-4 after reset: %d", got)
	}

	// Rotating the shared policy ends every inheriting preview's sessions and the shared grant.
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "rotated secret"})
	for _, n := range []int{4, 5} {
		if got := status(n); got != 302 {
			t.Fatalf("pr-%d after rotation: %d", n, got)
		}
	}
	tx = b.startLogin("pr-4."+docs, "/")
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	if info.PasswordGranted || info.AutoContinue {
		t.Fatalf("grant survived rotation: %+v", info)
	}
}

func TestExpiredOverrideAtFirstDeploy(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "private"})
	e.putAccess(alice, projectPreviewAccessPath("docs", 7), apitypes.AccessUpdate{Mode: "public"})
	var tok apitypes.ProjectToken
	e.must(e.call("POST", projectTokensPath("docs"), alice, apitypes.TokenCreateRequest{Preview: 7, Scopes: []string{"preview:read"}}, &tok))
	e.clock.Advance(e.cfg.Previews.TTL.D())
	d := e.mustDeploy(e.mint("acme/docs", pr(7)), apitypes.DeployRequest{}, site{"index.html": "pr7"})
	if d.Access != "private" {
		t.Fatalf("first deployment inherited %q", d.Access)
	}
	if code, _ := e.body("pr-7."+docs, "/"); code != 401 {
		t.Fatalf("first request: %d", code)
	}
	if p := e.browser().do("GET", e.siteURL("pr-7."+docs)+"/", nil, map[string]string{"Authorization": "Bearer " + tok.Token}); p.status != 401 {
		t.Fatalf("expired PR token: %d", p.status)
	}
}

func TestDeleteBeforeRegistration(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	path := projectTokensPath("fakeforge/acme/docs")
	for _, n := range []int64{42, 43} {
		e.must(e.call("POST", path, alice, apitypes.TokenCreateRequest{Preview: n}, nil))
	}
	e.must(e.call("DELETE", "/api/v1/projects/_/previews/42", e.mint("acme/docs", pr(42)), nil, nil))
	var tokens []apitypes.ProjectToken
	e.must(e.call("GET", path, alice, nil, &tokens))
	if len(tokens) != 1 || tokens[0].Preview == nil || *tokens[0].Preview != 43 {
		t.Fatal("expected only the PR 43 token to remain")
	}
	e.wantErr(e.call("GET", projectPath("docs"), alice, nil, nil), 404, "project_not_found")
}

func TestViewerCodeLifetime(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: "password", Password: "shared secret"})
	b := e.browser()
	b.passwordSignIn("pr-4."+docs, "/", "shared secret")
	tx := b.startLogin("pr-3."+docs, "/")
	r, err := b.complete(tx)
	e.must(err)
	e.must(e.call("DELETE", "/api/v1/projects/docs/previews/3", alice, nil, nil))
	e.mustDeploy(e.mint("acme/docs", pr(3)), apitypes.DeployRequest{}, site{"index.html": "new"})
	if p := b.open(r.RedirectURL); p.status != 400 {
		t.Fatalf("code from deleted preview: %d", p.status)
	}
	if p := b.open(e.siteURL("pr-4."+docs) + "/"); p.status != 200 {
		t.Fatalf("sibling session: %d", p.status)
	}
	tx = b.startLogin("pr-3."+docs, "/")
	var info apitypes.ViewerTransaction
	e.must(b.api("GET", apitypes.ViewerTransactionPath(tx), nil, &info))
	e.clock.Advance(info.ExpiresAt.Sub(e.clock.Now()) - 5*time.Second)
	r, err = b.complete(tx)
	e.must(err)
	e.clock.Advance(10 * time.Second)
	if p := b.open(r.RedirectURL); p.status != 400 {
		t.Fatalf("code from expired transaction: %d", p.status)
	}
}

// Changing access warns right away when it publishes a private repository's site.
func TestAccessChangeWarnsAboutPrivateRepository(t *testing.T) {
	e, alice := protectedSetup(t)
	e.ff.UpdateState(func(st *fakeforge.State) {
		for i := range st.Repos {
			if st.Repos[i].Owner == "acme" && st.Repos[i].Name == "docs" {
				st.Repos[i].Private = true
			}
		}
	})
	res := e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "public"})
	if len(res.Access.Warnings) != 1 || !strings.Contains(res.Access.Warnings[0], "production is public, but fakeforge/acme/docs is private") {
		t.Fatalf("warnings %q", res.Access.Warnings)
	}
	res = e.putAccess(alice, projectPreviewAccessPath("docs", 7), apitypes.AccessUpdate{Mode: "public"})
	if len(res.Access.Warnings) != 1 || !strings.Contains(res.Access.Warnings[0], "preview 7 is public") {
		t.Fatalf("preview warnings %q", res.Access.Warnings)
	}
	// Reading a preview's access repeats its warning.
	var one apitypes.PreviewAccess
	e.must(e.call("GET", projectPreviewAccessPath("docs", 7), alice, nil, &one))
	var all apitypes.Page[apitypes.Preview]
	e.must(e.call("GET", "/api/v1/projects/docs/previews", alice, nil, &all))
	if i := slices.IndexFunc(all.Items, func(v apitypes.Preview) bool { return v.Number == 7 }); len(one.Warnings) != 1 || i < 0 || len(all.Items[i].Access.Warnings) != 1 {
		t.Fatalf("warnings %q, previews %+v", one.Warnings, all.Items)
	}
	if res = e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: "private"}); len(res.Access.Warnings) != 0 {
		t.Fatalf("warnings for private access %q", res.Access.Warnings)
	}
}
