package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/api"
)

func TestManagementBrowser(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	e.ff.AutoApprove = "alice"
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Path == "/projects" || req.URL.Path == "/login" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	agent := ""
	call := func(method, path, body, origin, csrf, auth string, want int, out any) {
		t.Helper()
		req, err := http.NewRequest(method, e.url+"/api/v1/"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if csrf != "" {
			req.Header.Set("X-Forge-Pages-CSRF", csrf)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		req.Header.Set("User-Agent", agent)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatalf("%s %d %s", path, resp.StatusCode, raw)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	const body = `{"forge":"fakeforge","intent":"login","return_to":"/projects"}`
	var start wire.BrowserStart
	call("POST", "auth/browser", body, "https://other.pages.localhost", "", "", 403, nil)
	call("POST", "auth/browser", strings.Replace(body, "/projects", "//example.org", 1), e.url, "", "", 400, nil)
	// Denying the login at the forge keeps where it was going, so trying again leads there.
	call("POST", "auth/browser", strings.Replace(body, "/projects", "/projects/docs?page=2", 1), e.url, "", "", 200, &start)
	denied, _ := url.Parse(start.AuthorizationURL)
	back, err := c.Get(e.url + "/auth/fakeforge/callback?error=access_denied&state=" + url.QueryEscape(denied.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	back.Body.Close()
	if got := back.Header.Get("Location"); got != "/login?error=login_failed&return_to=%2Fprojects%2Fdocs%3Fpage%3D2" {
		t.Fatalf("denied login: %q", got)
	}
	call("POST", "auth/browser", body, e.url, "", "", 200, &start)
	origin, _ := url.Parse(e.url)
	binding := jar.Cookies(origin)
	callback := func(forge string) string {
		t.Helper()
		u, err := url.Parse(start.AuthorizationURL)
		if err != nil || u.Query().Get("state") == "" || u.Query().Get("code_challenge_method") != "S256" {
			t.Fatal("expected OAuth state and PKCE")
		}
		return e.url + "/auth/" + forge + "/callback?code=invalid&state=" + url.QueryEscape(u.Query().Get("state"))
	}
	expired := func(client *http.Client, target string) {
		t.Helper()
		r, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/login?error=login_expired" {
			t.Fatalf("expected expired login, got %d %q", r.StatusCode, r.Header.Get("Location"))
		}
	}
	expired(&http.Client{CheckRedirect: c.CheckRedirect}, callback("fakeforge"))
	expired(c, callback("wrongforge"))
	expired(c, callback("fakeforge")+"tampered")
	resp, err := c.Get(start.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/projects" {
		t.Fatalf("callback %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Even a replay with the original binding must fail after consumption.
	jar.SetCookies(origin, binding)
	expired(c, resp.Request.URL.String())
	var session wire.BrowserSession
	call("GET", "auth/session", "", "", "", "", 200, &session)
	if session.CSRFToken == "" || session.Account.Name != "alice" || session.Account.Role != "admin" {
		t.Fatal("missing account or CSRF")
	}
	// Rebuild the router with management off, keeping the same session store.
	disabled := *e.cfg
	disabled.Web.Enabled = false
	router := (&api.API{Cfg: &disabled, Store: e.srv.Store, Accounts: e.srv.Accounts, Viewer: e.srv.Viewer, Log: e.srv.Log, Now: e.clock.Now}).Handler()
	req := httptest.NewRequest(http.MethodGet, e.url+apitypes.MePath, nil)
	for _, cookie := range jar.Cookies(origin) {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled dashboard accepted session cookie: %d", rec.Code)
	}
	call("GET", "me", "", "", "", "", 200, nil)
	e.ff.AutoApprove = "dave"
	call("POST", "auth/browser", strings.Replace(body, "login", "link", 1), e.url, session.CSRFToken, "", 200, &start)
	linked, err := c.Get(start.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	linked.Body.Close()
	var after wire.BrowserSession
	call("GET", "auth/session", "", "", "", "", 200, &after)
	if after.CSRFToken != session.CSRFToken || after.Account.ID != session.Account.ID {
		t.Fatal("link replaced session")
	}
	var me apitypes.Me
	call("GET", "me", "", "", "", "", 200, &me)
	if len(me.Identities) != 2 {
		t.Fatalf("linked identities %v", me.Identities)
	}
	cli := e.mustLogin("alice", "")
	call("GET", "me", "", "", "", "Bearer invalid", 401, nil)
	call("POST", "auth/logout", "", "", "", "", 403, nil)
	call("POST", "auth/logout", "", "https://other.pages.localhost", session.CSRFToken, "", 403, nil)
	call("POST", "auth/logout", "", e.url, "wrong", "", 403, nil)
	var sessions wire.SessionPage
	call("GET", "me/sessions", "", "", "", "", 200, &sessions)
	if sessions.Total != 2 || sessions.Items[0].Current == sessions.Items[1].Current {
		t.Fatalf("sessions %+v", sessions)
	}
	// Sessions are named after the client that last used them. Unknown clients keep the last name.
	for _, tc := range []struct{ agent, auth, want string }{
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36", "", "Chrome 143 on desktop"},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36", "", "Chrome 144 on desktop"},
		{"curl/8.7.1", "", "Chrome 144 on desktop"},
		{"curl/8.7.1", "Bearer " + cli, "forge-pages CLI"},
		{"forge-pages/0.6.0", "Bearer " + cli, "forge-pages CLI v0.6.0"},
	} {
		agent = tc.agent
		call("GET", "me/sessions", "", "", "", tc.auth, 200, &sessions)
		i := slices.IndexFunc(sessions.Items, func(s wire.Session) bool { return s.Current })
		if i < 0 || sessions.Items[i].Client != tc.want {
			t.Errorf("%s: sessions %+v, want %q", tc.agent, sessions.Items, tc.want)
		}
	}
	// A sign-out that fails keeps the session and its cookie, so it can be tried again.
	if _, err := e.srv.Store.DB.Exec("CREATE TRIGGER keep_sessions BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'busy'); END"); err != nil {
		t.Fatal(err)
	}
	call("POST", "auth/logout", "", e.url, session.CSRFToken, "", 500, nil)
	call("GET", "auth/session", "", "", "", "", 200, nil)
	if _, err := e.srv.Store.DB.Exec("DROP TRIGGER keep_sessions"); err != nil {
		t.Fatal(err)
	}
	call("POST", "auth/logout", "", e.url, session.CSRFToken, "", 204, nil)
	call("GET", "auth/session", "", "", "", "", 401, nil)
	e.must(e.call("GET", apitypes.MePath, cli, nil, nil))
	call("POST", "auth/browser", body, e.url, "", "", 200, &start)
	e.clock.Advance(16 * time.Minute)
	expired(c, callback("fakeforge"))
	// A login that expired at the forge still says where it was going.
	call("POST", "auth/browser", strings.Replace(body, "/projects", "/projects/docs", 1), e.url, "", "", 200, &start)
	e.clock.Advance(16 * time.Minute)
	late, err := c.Get(callback("fakeforge"))
	if err != nil {
		t.Fatal(err)
	}
	late.Body.Close()
	if got := late.Header.Get("Location"); got != "/login?error=login_expired&return_to=%2Fprojects%2Fdocs" {
		t.Fatalf("late login: %q", got)
	}
}

func TestManagementContract(t *testing.T) {
	e := newEnv(t, "web: { enabled: false }")
	c, err := wire.NewClientWithResponses(e.url)
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.ServerInfoWithResponse(t.Context())
	if err != nil || info.JSON200 == nil || info.JSON200.WebEnabled {
		t.Fatalf("server info %v %v", info, err)
	}
	unauthorized, err := c.ListSessionsWithResponse(t.Context(), nil)
	if err != nil || unauthorized.StatusCode() != 401 || unauthorized.JSONDefault == nil || unauthorized.JSONDefault.Error.Code != "unauthenticated" {
		t.Fatalf("unauthorized %v %v", unauthorized, err)
	}
	token := e.mustLogin("alice", "")
	var repos wire.RepositoryPage
	e.must(e.call("GET", "/api/v1/repositories?forge=fakeforge&q=docs", token, nil, &repos))
	if repos.Total == 0 || repos.Items[0].Forge != "fakeforge" {
		t.Fatalf("repositories %+v", repos)
	}
	for _, query := range []string{"page=0", "page=bad", "page_size=101", "order=bad", "sort=secret", "page_size="} {
		e.wantErr(e.call("GET", "/api/v1/projects?"+query, token, nil, nil), 400, "invalid_pagination")
	}
	var page wire.SessionPage
	e.must(e.call("GET", "/api/v1/me/sessions?page=2", token, nil, &page))
	if page.Total != 1 || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("page %+v", page)
	}
	e.must(e.call("GET", "/api/v1/me/sessions", token, nil, &page))
	e.must(e.call("DELETE", "/api/v1/me/sessions/"+page.Items[0].ID, token, nil, nil))
	e.wantErr(e.call("GET", "/api/v1/me", token, nil, nil), 401, "session_invalid")
}

func TestManagementDisabled(t *testing.T) {
	e := newEnv(t, "web: { enabled: false }")
	cli := e.mustLogin("alice", "")
	e.must(e.call("GET", apitypes.MePath, cli, nil, nil))
	e.wantErr(e.call("GET", "/api/v1/auth/session", cli, nil, nil), 404, "not_found")
	e.wantErr(e.call("POST", "/api/v1/auth/browser", "", map[string]string{"forge": "fakeforge", "intent": "login"}, nil), 404, "not_found")
	var invite apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, cli, apitypes.InviteCreateRequest{}, &invite))
	if invite.Code == "" || invite.BrowserURL != "" {
		t.Fatal("disabled browser invite")
	}
	for _, path := range []string{"/login", "/projects", "/account/sessions", "/admin/tls", "/favicon.svg"} {
		resp, err := http.Get(e.url + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s returned %d", path, resp.StatusCode)
		}
	}
}

func TestManagementImpactAndRevocation(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	admin := e.mustLogin("alice", "")
	var invite apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, admin, apitypes.InviteCreateRequest{}, &invite))
	if invite.BrowserURL != e.url+"/login#invite="+invite.Code {
		t.Fatal("bad invite URL")
	}
	other := e.mustLogin("dave", invite.Code)
	second := e.mustLogin("dave", "")
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, other, nil, &me))
	path := userPath(me.Account.ID)
	e.wantErr(e.call("GET", path+"/impact", other, nil, nil), 403, "admin_required")
	var impact wire.ImpactPage
	e.must(e.call("GET", path+"/impact", admin, nil, &impact))
	if len(impact.Items) != 1 || impact.Items[0].Name != "fakeforge/dave" || impact.Items[0].Action != "disable" {
		t.Fatal(impact)
	}
	e.must(e.call("DELETE", "/api/v1/me/sessions?except_current=true", other, nil, nil))
	e.wantErr(e.call("GET", apitypes.MePath, second, nil, nil), 401, "session_invalid")
	e.must(e.call("GET", apitypes.MePath, other, nil, nil))
	e.must(e.call("DELETE", path+"/sessions", admin, nil, nil))
	e.wantErr(e.call("GET", apitypes.MePath, other, nil, nil), 401, "session_invalid")
	e.wantErr(e.call("POST", apitypes.NamespacesPath, admin, apitypes.NamespaceEnableRequest{Namespace: "fakeforge/acme", Identity: "fakeforge/dave"}, nil), 403, "not_namespace_admin")
	e.must(e.call("POST", apitypes.NamespacesPath, admin, apitypes.NamespaceEnableRequest{Namespace: "fakeforge/acme", Identity: "fakeforge/alice"}, nil))
	deployed := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "ok"})
	e.must(e.call("GET", "/api/v1/namespace-impact?namespace=fakeforge%2Facme", admin, nil, &impact))
	if impact.Total != 1 || impact.Items[0].Name != "docs" {
		t.Fatal(impact)
	}
	var detail apitypes.Deployment
	e.must(e.call("GET", fmt.Sprintf("/api/v1/projects/docs/deployments/%d", deployed.DeploymentID), admin, nil, &detail))
	if detail.ID != deployed.DeploymentID || detail.Capabilities.Rollback {
		t.Fatal(detail)
	}
}

// browserLogin signs user in through the dashboard OAuth flow and returns the browser and the
// session's CSRF value.
func browserLogin(t *testing.T, e *env, user string) (*http.Client, string) {
	t.Helper()
	e.ff.AutoApprove = user
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Path == "/projects" || req.URL.Path == "/login" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/auth/browser", strings.NewReader(`{"forge":"fakeforge","intent":"login"}`))
	req.Header.Set("Origin", e.url)
	req.Header.Set("Content-Type", "application/json")
	var start wire.BrowserStart
	browserJSON(t, c, req, http.StatusOK, &start)
	resp, err := c.Get(start.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/projects" {
		t.Fatalf("login of %s ended at %d %q", user, resp.StatusCode, resp.Header.Get("Location"))
	}
	req, _ = http.NewRequest(http.MethodGet, e.url+"/api/v1/auth/session", nil)
	var session wire.BrowserSession
	browserJSON(t, c, req, http.StatusOK, &session)
	return c, session.CSRFToken
}

func browserJSON(t *testing.T, c *http.Client, req *http.Request, want int, out any) {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %d %s", req.Method, req.URL.Path, resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
}

// Simultaneous first logins: exactly one becomes the admin (spec 12.1).
func TestManagementConcurrentBootstrap(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	type started struct {
		RequestID string `json:"request_id"`
		UserCode  string `json:"user_code"`
	}
	var logins []started
	for _, user := range []string{"alice", "bob", "carol"} {
		var s started
		e.must(e.call("POST", apitypes.LoginStartPath, "", map[string]string{"forge": "fakeforge"}, &s))
		if err := e.ff.ApproveDevice(s.UserCode, user); err != nil {
			t.Fatal(err)
		}
		logins = append(logins, s)
	}
	e.clock.Advance(2 * time.Second)
	results := make(chan string, len(logins))
	for _, s := range logins {
		go func() {
			resp, err := http.Post(e.url+apitypes.LoginPollPath, "application/json", strings.NewReader(`{"request_id":"`+s.RequestID+`"}`))
			if err != nil {
				results <- err.Error()
				return
			}
			defer resp.Body.Close()
			var poll struct {
				Status       string `json:"status"`
				SessionToken string `json:"session_token"`
				Error        *struct{ Code string }
			}
			_ = json.NewDecoder(resp.Body).Decode(&poll)
			switch {
			case poll.SessionToken != "":
				results <- poll.SessionToken
			case poll.Error != nil:
				results <- "error:" + poll.Error.Code
			default:
				results <- "status:" + poll.Status
			}
		}()
	}
	var sessions []string
	for range logins {
		if r := <-results; !strings.Contains(r, ":") {
			sessions = append(sessions, r)
		}
	}
	if len(sessions) != 1 {
		t.Fatalf("%d logins succeeded on an unclaimed server, want 1", len(sessions))
	}
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, sessions[0], nil, &me))
	var users struct{ Total int }
	e.must(e.call("GET", apitypes.UsersPath, sessions[0], nil, &users))
	if me.Account.Role != "admin" || users.Total != 1 {
		t.Fatalf("role %s, %d accounts", me.Account.Role, users.Total)
	}
}

// Browser sessions expire with the CLI's TTL and stay apart from viewer sign-ins. Revoking every
// session of an account also drops its forge tokens.
func TestManagementSessionLifetimeAndIsolation(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	alice := e.mustLogin("alice", "")
	var invite apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &invite))
	e.mustLogin("bob", invite.Code)
	browser, _ := browserLogin(t, e, "bob")
	me := func(c *http.Client, want int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.url+apitypes.MePath, nil)
		browserJSON(t, c, req, want, nil)
	}
	me(browser, http.StatusOK)

	// The management session is no viewer sign-in, and viewer cookies are no management session.
	req, _ := http.NewRequest(http.MethodGet, e.url+apitypes.ViewerSessionPath, nil)
	var viewer apitypes.ViewerSession
	browserJSON(t, browser, req, http.StatusOK, &viewer)
	if len(viewer.Identities) != 0 {
		t.Fatalf("management login signed in to the viewer: %+v", viewer.Identities)
	}
	origin, _ := url.Parse(e.url)
	viewerOnly, _ := cookiejar.New(nil)
	for _, c := range browser.Jar.Cookies(origin) {
		if !strings.Contains(c.Name, "management") {
			viewerOnly.SetCookies(origin, []*http.Cookie{c})
		}
	}
	me(&http.Client{Jar: viewerOnly}, http.StatusUnauthorized)

	// Revoking every session of bob ends the browser session and drops his forge tokens.
	var users wire.UserPage
	e.must(e.call("GET", apitypes.UsersPath+"?q=bob", alice, nil, &users))
	bob := users.Items[0]
	e.must(e.call("DELETE", userPath(bob.ID)+"/sessions", alice, nil, nil))
	me(browser, http.StatusUnauthorized)
	e.must(e.call("GET", apitypes.UsersPath+"?q=bob", alice, nil, &users))
	if users.Items[0].Identities[0].LoggedIn {
		t.Fatal("forge token kept after revoking every session")
	}

	// A new browser session expires after the session TTL, like a CLI session.
	browser, _ = browserLogin(t, e, "bob")
	cli := e.mustLogin("bob", "")
	e.clock.Advance(e.cfg.Sessions.TTL.D() + time.Minute)
	me(browser, http.StatusUnauthorized)
	e.wantErr(e.call("GET", apitypes.MePath, cli, nil, nil), 401, "session_invalid")

	// Expiry, unlike signing out, keeps the forge tokens: bob's project tokens for private repositories
	// still need them.
	e.srv.GC(t.Context())
	ids, err := e.srv.Store.ListAccountIdentities(t.Context(), bob.ID)
	if err != nil || len(ids) != 1 || ids[0].AccessToken == nil {
		t.Fatal("forge token dropped when the sessions expired")
	}
}

// The removal preview lists what removing an account revokes, and removal does it (spec 2.2).
func TestAccountRemovalRevokesProjectTokens(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	var invite apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &invite))
	bob := e.mustLogin("bob", invite.Code)
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, bob, nil, &me))
	spa := projectTokensPath("fakeforge/acme/spa")
	e.must(e.call("POST", spa, bob, map[string]any{"description": "bob's ci"}, nil))
	e.must(e.call("POST", spa, alice, map[string]any{"description": "alice's ci"}, nil))

	var impact wire.ImpactPage
	e.must(e.call("GET", userPath(me.Account.ID)+"/impact?sort=kind", alice, nil, &impact))
	kinds := map[string]string{}
	for _, i := range impact.Items {
		kinds[string(i.Kind)] = i.Name + " " + string(i.Action)
	}
	if impact.Total != 2 || !strings.HasPrefix(kinds["token"], "fakeforge/acme/spa #") || kinds["namespace"] != "fakeforge/bob disable" {
		t.Fatalf("impact %+v", impact.Items)
	}

	e.must(e.call("DELETE", userPath(me.Account.ID), alice, nil, nil))
	var tokens []apitypes.ProjectToken
	e.must(e.call("GET", spa, alice, nil, &tokens))
	if len(tokens) != 1 || tokens[0].Description != "alice's ci" {
		t.Fatalf("tokens after removal %+v", tokens)
	}
	e.wantErr(e.call("GET", userPath(me.Account.ID)+"/impact", alice, nil, nil), 404, "user_not_found")
}

// TestInviteBrowserLink: an invite carries a browser link only where the dashboard can redeem it.
func TestInviteBrowserLink(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		link       bool
	}{
		{"default", "", true},
		{"enabled", "web: { enabled: true }", true},
		{"disabled", "web: { enabled: false }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, tc.yaml)
			admin := e.mustLogin("alice", "")
			var inv apitypes.Invite
			e.must(e.call("POST", apitypes.InvitesPath, admin, apitypes.InviteCreateRequest{}, &inv))
			want := ""
			if tc.link {
				want = e.url + "/login#invite=" + inv.Code
			}
			if inv.Code == "" || inv.BrowserURL != want {
				t.Fatalf("invite %+v, want browser link %q", inv, want)
			}
			var raw map[string]any
			e.must(e.call("POST", apitypes.InvitesPath, admin, apitypes.InviteCreateRequest{}, &raw))
			if _, ok := raw["browser_url"]; ok != tc.link {
				t.Fatalf("browser_url present=%v in %v", ok, raw)
			}
			out, _, err := e.runCLI(e.loggedInVars(admin), "invite", "create")
			if err != nil || !strings.Contains(out, "--invite ") || strings.Contains(out, "/login#invite=") != tc.link {
				t.Fatalf("invite create: %v\n%s", err, out)
			}
		})
	}
}

// TestBrowserLoginFlood: unauthenticated login starts can't lock the dashboard or the CLI out. A
// flood displaces the oldest pending logins instead of filling a cap, and dashboard starts have
// a rate limit of their own.
func TestBrowserLoginFlood(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }\naccess: { trusted_proxies: [127.0.0.1] }")
	e.ff.AutoApprove = "alice"
	browser := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			if req.URL.Path == "/projects" || req.URL.Path == "/login" {
				return http.ErrUseLastResponse
			}
			return nil
		}}
	}
	start := func(c *http.Client, ip string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/auth/browser", strings.NewReader(`{"forge":"fakeforge","intent":"login"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", e.url)
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out wire.BrowserStart
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out.AuthorizationURL
	}
	finish := func(c *http.Client, target string) string {
		t.Helper()
		resp, err := c.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.Header.Get("Location")
	}

	e.clock.Freeze()
	early := browser()
	_, earlyURL := start(early, "192.0.2.1")
	attacker := &http.Client{}
	for i := range 600 {
		if i%30 == 29 {
			e.clock.Advance(time.Second)
		}
		if code, _ := start(attacker, fmt.Sprintf("198.51.100.%d", i%200)); code != http.StatusOK {
			t.Fatalf("start %d: %d", i, code)
		}
	}
	var pending int
	if err := e.srv.Store.DB.QueryRow("SELECT COUNT(*) FROM browser_logins").Scan(&pending); err != nil || pending != 512 {
		t.Fatalf("%d pending logins, %v", pending, err)
	}
	// The earliest login was displaced; a new one completes.
	if got := finish(early, earlyURL); got != "/login?error=login_expired" {
		t.Fatalf("displaced login: %q", got)
	}
	late := browser()
	if code, target := start(late, "192.0.2.1"); code != http.StatusOK || finish(late, target) != "/projects" {
		t.Fatalf("login after the flood: %d", code)
	}

	// Exhausting the dashboard's per-second limit leaves CLI logins alone.
	e.clock.Advance(time.Second)
	for i := range 30 {
		start(attacker, fmt.Sprintf("203.0.113.%d", i))
	}
	if code, _ := start(attacker, "203.0.113.30"); code != http.StatusTooManyRequests {
		t.Fatalf("31st start in a second: %d", code)
	}
	if _, err := e.login("bob", ""); err != nil && err.Code == "login_busy" {
		t.Fatalf("CLI login throttled by dashboard starts: %v", err)
	}
}

// One client can't use up the logins all clients share: it runs into a limit of its own first.
func TestLoginStartsPerClient(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }\naccess: { trusted_proxies: [127.0.0.1] }")
	e.clock.Freeze()
	start := func(path, body, ip string) *http.Response {
		t.Helper()
		e.clock.Advance(100 * time.Millisecond) // stays below the shared limit per second
		req, _ := http.NewRequest(http.MethodPost, e.url+path, strings.NewReader(body))
		req.Header.Set("Origin", e.url)
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	dashboard := func(ip string) *http.Response {
		return start("/api/v1/auth/browser", `{"forge":"fakeforge","intent":"login"}`, ip)
	}
	cli := func(ip string) *http.Response {
		return start(apitypes.LoginStartPath, `{"forge":"fakeforge"}`, ip)
	}
	const flooder, other = "198.51.100.1", "192.0.2.1"
	for name, kind := range map[string]func(string) *http.Response{"dashboard": dashboard, "CLI": cli} {
		for i := range 30 {
			if resp := kind(flooder); resp.StatusCode != http.StatusOK {
				t.Fatalf("%s login %d: %d", name, i+1, resp.StatusCode)
			}
		}
		if resp := kind(flooder); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("31st %s login in a minute: %d %v", name, resp.StatusCode, resp.Header)
		}
		if resp := kind(other); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s login of another client: %d", name, resp.StatusCode)
		}
	}
}

// TestCookieSessionRefusesCrossSiteRequests: hosted sites share the registrable domain, so the
// browser sends the SameSite=Strict cookie with their requests. Fetch metadata tells them apart.
func TestCookieSessionRefusesCrossSiteRequests(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	bearer := e.mustLogin("alice", "")
	c, _ := browserLogin(t, e, "alice")
	get := func(site, token string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.url+apitypes.MePath, nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		client := c
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			client = http.DefaultClient
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for site, want := range map[string]int{"": 200, "same-origin": 200, "none": 200, "same-site": 403, "cross-site": 403} {
		if got := get(site, ""); got != want {
			t.Errorf("cookie with Sec-Fetch-Site %q: %d, want %d", site, got, want)
		}
		if got := get(site, bearer); got != 200 {
			t.Errorf("bearer with Sec-Fetch-Site %q: %d", site, got)
		}
	}
	// The repository search behind an <img> on a hosted site is refused before it reaches the forge.
	req, _ := http.NewRequest(http.MethodGet, e.url+"/api/v1/repositories?q=x", nil)
	req.Header.Set("Sec-Fetch-Site", "same-site")
	browserJSON(t, c, req, 403, nil)
}
