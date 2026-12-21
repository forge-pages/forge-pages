package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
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
	call("POST", "auth/browser", body, e.url, "", "", 200, &start)
	origin, _ := url.Parse(e.url)
	binding := jar.Cookies(origin)
	callback := func(forge string) string {
		t.Helper()
		u, err := url.Parse(start.AuthorizationUrl)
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
	resp, err := c.Get(start.AuthorizationUrl)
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
	if session.CsrfToken == "" || session.Account.Name != "alice" || session.Account.Role != "admin" {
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
	call("POST", "auth/browser", strings.Replace(body, "login", "link", 1), e.url, session.CsrfToken, "", 200, &start)
	linked, err := c.Get(start.AuthorizationUrl)
	if err != nil {
		t.Fatal(err)
	}
	linked.Body.Close()
	var after wire.BrowserSession
	call("GET", "auth/session", "", "", "", "", 200, &after)
	if after.CsrfToken != session.CsrfToken || after.Account.ID != session.Account.ID {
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
	call("POST", "auth/logout", "", "https://other.pages.localhost", session.CsrfToken, "", 403, nil)
	call("POST", "auth/logout", "", e.url, "wrong", "", 403, nil)
	var sessions wire.SessionPage
	call("GET", "me/sessions", "", "", "", "", 200, &sessions)
	if sessions.Total != 2 || sessions.Items[0].Current == sessions.Items[1].Current {
		t.Fatalf("sessions %+v", sessions)
	}
	call("POST", "auth/logout", "", e.url, session.CsrfToken, "", 204, nil)
	call("GET", "auth/session", "", "", "", "", 401, nil)
	e.must(e.call("GET", apitypes.MePath, cli, nil, nil))
	call("POST", "auth/browser", body, e.url, "", "", 200, &start)
	e.clock.Advance(16 * time.Minute)
	expired(c, callback("fakeforge"))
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
	e.must(e.call("DELETE", "/api/v1/me/sessions/"+page.Items[0].Id, token, nil, nil))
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
	path := apitypes.UserPath(me.Account.ID)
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
