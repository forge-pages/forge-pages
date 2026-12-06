package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/internal/config"
	"github.com/forge-pages/forge-pages/internal/deploy"
	"github.com/forge-pages/forge-pages/internal/fakeforge"
	"github.com/forge-pages/forge-pages/internal/server"
)

const (
	docs = "docs-acme.pages.test"
	spa  = "spa-acme.pages.test"
)

func pr(n int) string { return fmt.Sprintf("refs/pull/%d/merge", n) }

const main = "refs/heads/main"

// The M1 path: first login claims the server, namespace enable, production and preview deploys,
// and the CI authorization rules of spec 3.3.
func TestDeployFlow(t *testing.T) {
	e := newEnv(t, "")

	var info struct{ Unclaimed bool }
	e.must(e.call("GET", "/api/v1/server", "", nil, &info))
	if !info.Unclaimed {
		t.Fatal("a fresh server should be unclaimed")
	}
	alice := e.mustLogin("alice", "")
	var me struct {
		Account struct{ Role string }
	}
	e.must(e.call("GET", "/api/v1/me", alice, nil, &me))
	if me.Account.Role != "admin" {
		t.Fatalf("first login should be admin, got %q", me.Account.Role)
	}

	site1 := site{"index.html": "<h1>v1</h1>", "about.html": "about", "assets/app.js": "js"}

	_, err := e.deploy(e.mint("acme/docs", main), deploy.Request{}, site1)
	e.wantErr(err, 403, "namespace_not_enabled")

	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{CommitSHA: "abc"}, site1)
	if res.Project != "docs-acme" || res.Environment != "production" || res.URL != e.siteURL(docs) {
		t.Fatalf("unexpected result %+v", res)
	}
	if code, body := e.body(docs, "/"); code != 200 || body != "<h1>v1</h1>" {
		t.Fatalf("GET / = %d %q", code, body)
	}
	if code, _ := e.body(docs, "/about"); code != 200 {
		t.Fatalf("clean URL /about = %d", code)
	}
	if code, _ := e.body("pr-1."+docs, "/"); code != 404 {
		t.Fatalf("missing preview = %d", code)
	}

	// A PR pipeline deploys a preview, automatically.
	res = e.mustDeploy(e.mint("acme/docs", pr(5)), deploy.Request{}, site{"index.html": "preview"})
	if res.Environment != "pr-5" || res.URL != e.siteURL("pr-5."+docs) {
		t.Fatalf("unexpected preview result %+v", res)
	}
	resp := e.get("pr-5."+docs, "/")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("preview: %d, X-Robots-Tag %q", resp.StatusCode, resp.Header.Get("X-Robots-Tag"))
	}
	if code, body := e.body(docs, "/"); code != 200 || body != "<h1>v1</h1>" {
		t.Fatalf("production changed by a preview: %d %q", code, body)
	}

	// Authorization rules.
	_, err = e.deploy(e.mint("acme/docs", pr(5)), deploy.Request{Target: deploy.TargetProduction}, site1)
	e.wantErr(err, 403, "production_from_pr")
	_, err = e.deploy(e.mint("acme/docs", pr(5)), deploy.Request{Target: deploy.TargetPreview, Preview: 6}, site1)
	e.wantErr(err, 403, "preview_mismatch")
	_, err = e.deploy(e.mint("acme/docs", "refs/heads/feature"), deploy.Request{}, site1)
	e.wantErr(err, 403, "not_production_branch")
	_, err = e.deploy(e.mint("bob/notes", main), deploy.Request{}, site1)
	e.wantErr(err, 403, "namespace_not_enabled")
	_, err = e.deploy(e.mint("acme/docs", main, func(o *fakeforge.MintOptions) { o.Audience = "https://elsewhere" }), deploy.Request{}, site1)
	e.wantErr(err, 401, "invalid_token")
	_, err = e.deploy(e.mint("acme/docs", main, func(o *fakeforge.MintOptions) { o.Age = time.Hour }), deploy.Request{}, site1)
	e.wantErr(err, 401, "invalid_token")
	_, err = e.deploy("fp_nope", deploy.Request{}, site1)
	e.wantErr(err, 401, "invalid_token")

	// Changing the production branch (repo admin) moves production.
	e.must(e.call("PATCH", "/api/v1/projects/docs-acme", alice, map[string]string{"production_branch": "release"}, nil))
	_, err = e.deploy(e.mint("acme/docs", main), deploy.Request{}, site1)
	e.wantErr(err, 403, "not_production_branch")
	e.mustDeploy(e.mint("acme/docs", "refs/heads/release"), deploy.Request{}, site1)

	// Deleting the preview with the CI token of a PR pipeline (project ref "_").
	var del struct{ Deleted bool }
	e.must(e.call("DELETE", "/api/v1/projects/_/previews/5", e.mint("acme/docs", pr(5)), nil, &del))
	if !del.Deleted {
		t.Fatal("preview not deleted")
	}
	if code, _ := e.body("pr-5."+docs, "/"); code != 404 {
		t.Fatalf("deleted preview still serves: %d", code)
	}
	e.must(e.call("DELETE", "/api/v1/projects/_/previews/5", e.mint("acme/docs", pr(5)), nil, &del))
	if del.Deleted {
		t.Fatal("second delete should be a no-op")
	}
}

func TestGitLabAndForgejoTokens(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	for _, shape := range []string{"gitlab", "forgejo"} {
		t.Run(shape, func(t *testing.T) {
			res := e.mustDeploy(e.mint("acme/spa", main, func(o *fakeforge.MintOptions) { o.Shape = shape }), deploy.Request{}, site{"index.html": shape})
			if res.Project != "spa-acme" || res.Environment != "production" {
				t.Fatalf("%+v", res)
			}
			ref := pr(3)
			if shape == "gitlab" {
				ref = "refs/heads/feature" // GitLab MR pipelines run on the source branch
			}
			res = e.mustDeploy(e.mint("acme/spa", ref, func(o *fakeforge.MintOptions) {
				o.Shape = shape
				o.PipelineSource = "merge_request_event"
			}), deploy.Request{Target: deploy.TargetPreview, Preview: 3}, site{"index.html": "pr"})
			if res.Environment != "pr-3" {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestServingRules(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	cleanOff := false
	cfg := config.Repo{
		SPA: true, CleanURLs: &cleanOff, NotFound: "404.html",
		Redirects: []config.Redirect{{From: "/blog/*", To: "/posts/:splat", Status: 302}},
		Headers:   []config.HeaderRule{{For: "/assets/*", Set: map[string]string{"Cache-Control": "immutable"}}},
	}
	e.mustDeploy(e.mint("acme/spa", main), deploy.Request{Config: cfg}, site{
		"index.html": "app", "404.html": "missing", "assets/app.js": "js", "about.html": "about",
	})
	resp := e.get(spa, "/blog/a/b")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/posts/a/b" {
		t.Fatalf("redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if code, body := e.body(spa, "/some/route"); code != 200 || body != "app" {
		t.Fatalf("spa fallback: %d %q", code, body)
	}
	if code, body := e.body(spa, "/missing.png"); code != 404 || body != "missing" {
		t.Fatalf("asset 404: %d %q", code, body)
	}
	resp = e.get(spa, "/assets/app.js")
	if resp.Header.Get("Cache-Control") != "immutable" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", resp.Header)
	}
	// Unknown host under the base domain, and an unknown custom domain.
	if code, _ := e.body("nope.pages.test", "/"); code != 404 {
		t.Fatalf("unknown project = %d", code)
	}
	if code, _ := e.body("www.example.org", "/"); code != 404 {
		t.Fatalf("unknown domain = %d", code)
	}
	// The API is not reachable on site hosts.
	if code, _ := e.body(spa, "/api/v1/server"); code != 200 && code != 404 {
		t.Fatalf("api on site host = %d", code)
	} else if code == 200 {
		if _, body := e.body(spa, "/api/v1/server"); strings.Contains(body, "base_domain") {
			t.Fatal("the API answered on a site host")
		}
	}
}

func TestLoginsAndInvites(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")

	_, err := e.login("bob", "")
	e.wantErr(err, 403, "not_invited")

	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	if !strings.HasPrefix(inv.Code, "fpi_") {
		t.Fatalf("invite code %q", inv.Code)
	}
	bob := e.mustLogin("bob", inv.Code)
	var me struct {
		Account struct {
			ID   int64
			Role string
		}
	}
	e.must(e.call("GET", "/api/v1/me", bob, nil, &me))
	if me.Account.Role != "member" {
		t.Fatalf("bob role %q", me.Account.Role)
	}
	bobID := me.Account.ID

	// An invite is single-use.
	_, err = e.login("carol", inv.Code)
	e.wantErr(err, 403, "invite_invalid")

	// Logging in again needs no invite and reuses the account.
	bob2 := e.mustLogin("bob", "")
	e.must(e.call("GET", "/api/v1/me", bob2, nil, &me))
	if me.Account.ID != bobID {
		t.Fatal("second login created a new account")
	}

	// Members can't do admin things.
	e.wantErr(e.call("POST", "/api/v1/invites", bob, map[string]any{}, nil), 403, "admin_required")
	e.wantErr(e.call("GET", "/api/v1/users", bob, nil, nil), 403, "admin_required")

	// The last admin can't be demoted or removed.
	e.must(e.call("GET", "/api/v1/me", alice, nil, &me))
	aliceID := me.Account.ID
	e.wantErr(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", aliceID), alice, map[string]string{"role": "member"}, nil), 409, "last_admin")
	e.must(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), alice, map[string]string{"role": "admin"}, nil))
	e.must(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", aliceID), alice, map[string]string{"role": "member"}, nil))

	// Logout revokes the session.
	e.must(e.call("POST", "/api/v1/auth/logout", bob2, nil, nil))
	e.wantErr(e.call("GET", "/api/v1/me", bob2, nil, nil), 401, "session_invalid")
	e.must(e.call("GET", "/api/v1/me", bob, nil, nil))

	// Removing bob revokes his sessions.
	e.must(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", aliceID), bob, map[string]string{"role": "admin"}, nil))
	e.must(e.call("DELETE", fmt.Sprintf("/api/v1/users/%d", bobID), alice, nil, nil))
	e.wantErr(e.call("GET", "/api/v1/me", bob, nil, nil), 401, "session_invalid")

	// Sessions never come from cookies.
	req, _ := http.NewRequest(http.MethodGet, e.url+"/api/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: alice})
	e.wantErr(e.send(req, nil), 401, "unauthenticated")
}

func TestBrowserLogin(t *testing.T) {
	e := newEnv(t, "")
	var start struct {
		RequestID  string `json:"request_id"`
		Mode       string `json:"mode"`
		BrowserURL string `json:"browser_url"`
	}
	e.must(e.call("POST", "/api/v1/auth/device", "", map[string]string{"mode": "browser"}, &start))
	if start.Mode != "browser" || !strings.HasPrefix(start.BrowserURL, e.url+"/auth/fakeforge/start") {
		t.Fatalf("%+v", start)
	}
	e.ff.AutoApprove = "carol"
	resp, err := http.Get(start.BrowserURL) // follows: start → forge authorize → approve → callback
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback = %d", resp.StatusCode)
	}
	var res struct {
		Status  string
		Account struct{ Name, Role string }
	}
	e.must(e.call("POST", "/api/v1/auth/poll", "", map[string]string{"request_id": start.RequestID}, &res))
	if res.Status != "done" || res.Account.Name != "carol" || res.Account.Role != "admin" {
		t.Fatalf("%+v", res)
	}

	// A callback with a forged state is rejected.
	resp, err = http.Get(e.url + "/auth/fakeforge/callback?code=x&state=forged")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("forged state = %d", resp.StatusCode)
	}
}

func TestIdentityLinkingNeedsSession(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	// Linking the same identity again is a no-op; a second identity of the same forge is refused
	// when it's already used by another account.
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	e.mustLogin("dave", inv.Code)
	_, err := e.loginAs("dave", "", alice)
	e.wantErr(err, 409, "identity_linked")
}

// Permissions are checked live on the forge (spec 2.4).
func TestPermissionMatrix(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "1"})
	latest := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "2"})
	e.mustDeploy(e.mint("acme/docs", pr(4)), deploy.Request{}, site{"index.html": "p"})

	var inv struct{ Code string }
	session := map[string]string{}
	for _, u := range []string{"bob", "carol", "dave"} {
		e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	// acme/docs: bob write, carol read, dave nothing (public repo: read).
	proj := "/api/v1/projects/" + url.PathEscape("fakeforge/acme/docs")
	for _, u := range []string{"bob", "carol", "dave"} {
		e.must(e.call("GET", proj, session[u], nil, nil)) // public repo → readable
	}
	e.wantErr(e.call("DELETE", "/api/v1/projects/docs-acme/previews/4", session["carol"], nil, nil), 403, "forbidden")
	e.wantErr(e.call("POST", "/api/v1/projects/docs-acme/rollback", session["carol"], map[string]any{}, nil), 403, "forbidden")
	e.must(e.call("POST", "/api/v1/projects/docs-acme/rollback", session["bob"], map[string]any{}, nil))
	e.wantErr(e.call("PATCH", "/api/v1/projects/docs-acme", session["bob"], map[string]string{"production_branch": "x"}, nil), 403, "forbidden")
	e.wantErr(e.call("POST", "/api/v1/projects/docs-acme/tokens", session["bob"], map[string]any{}, nil), 403, "forbidden")
	e.wantErr(e.call("DELETE", "/api/v1/projects/docs-acme", session["bob"], nil, nil), 403, "forbidden")
	e.must(e.call("DELETE", "/api/v1/projects/docs-acme/previews/4", session["bob"], nil, nil))

	// Permission changes on the forge apply after the cache TTL.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["carol"] = "write"
			}
		}
	})
	e.clock.Advance(61 * time.Second)
	e.must(e.call("POST", "/api/v1/projects/docs-acme/rollback", session["carol"], map[string]any{"deployment_id": latest.DeploymentID}, nil))

	// Private repos are invisible to outsiders; namespace admin is checked on the forge.
	e.wantErr(e.call("POST", "/api/v1/namespaces", session["carol"], map[string]string{"namespace": "fakeforge/bob"}, nil), 403, "not_namespace_admin")
	e.wantErr(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme", session["bob"], nil, nil), 403, "not_namespace_admin")
	e.must(e.call("POST", "/api/v1/namespaces", session["bob"], map[string]string{"namespace": "fakeforge/bob"}, nil))
	var projects []struct{ Name string }
	e.must(e.call("GET", "/api/v1/projects", session["dave"], nil, &projects))
	for _, p := range projects {
		if p.Name == "notes-bob" {
			t.Fatal("dave sees bob's private project")
		}
	}
}

func TestDeployTokens(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	// Tokens can be created before the project exists.
	var tok struct {
		ID    int64
		Token string
	}
	e.must(e.call("POST", "/api/v1/projects/"+url.PathEscape("fakeforge/acme/spa")+"/tokens", alice, map[string]any{"description": "ci"}, &tok))
	if !strings.HasPrefix(tok.Token, "fp_") {
		t.Fatalf("token %q", tok.Token)
	}
	_, err := e.deploy(tok.Token, deploy.Request{}, site{"index.html": "x"})
	e.wantErr(err, 403, "production_not_allowed")
	res := e.mustDeploy(tok.Token, deploy.Request{Target: deploy.TargetPreview, Preview: 2}, site{"index.html": "x"})
	if res.Project != "spa-acme" || res.Environment != "pr-2" {
		t.Fatalf("%+v", res)
	}

	var prod struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/spa-acme/tokens", alice, map[string]any{"allow_production": true}, &prod))
	res = e.mustDeploy(prod.Token, deploy.Request{Target: deploy.TargetProduction}, site{"index.html": "prod"})
	if res.Environment != "production" {
		t.Fatalf("%+v", res)
	}

	// Deploy tokens can't manage anything.
	e.wantErr(e.call("GET", "/api/v1/me", prod.Token, nil, nil), 403, "session_required")

	e.must(e.call("DELETE", fmt.Sprintf("/api/v1/tokens/%d", tok.ID), alice, nil, nil))
	_, err = e.deploy(tok.Token, deploy.Request{Target: deploy.TargetPreview, Preview: 2}, site{"index.html": "x"})
	e.wantErr(err, 401, "invalid_token")

	// Expired tokens stop working.
	var short struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/spa-acme/tokens", alice, map[string]any{"expires": "1d"}, &short))
	e.clock.Advance(25 * time.Hour)
	_, err = e.deploy(short.Token, deploy.Request{Target: deploy.TargetPreview, Preview: 2}, site{"index.html": "x"})
	e.wantErr(err, 401, "invalid_token")
}

func TestNameBindingAndConflicts(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.enable(alice, "fakeforge/alice")
	res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{Config: config.Repo{Name: "handbook"}}, site{"index.html": "x"})
	if res.Project != "handbook" || res.URL != e.siteURL("handbook.pages.test") {
		t.Fatalf("%+v", res)
	}
	// Another repo can't take the name.
	_, err := e.deploy(e.mint("alice/blog", main), deploy.Request{Config: config.Repo{Name: "handbook"}}, site{"index.html": "x"})
	e.wantErr(err, 409, "name_taken")
	// name: in a preview doesn't rename.
	res = e.mustDeploy(e.mint("acme/docs", pr(1)), deploy.Request{Config: config.Repo{Name: "other"}}, site{"index.html": "x"})
	if res.Project != "handbook" || len(res.Warnings) == 0 {
		t.Fatalf("%+v", res)
	}
	// Reserved and invalid names are rejected.
	_, err = e.deploy(e.mint("alice/blog", main), deploy.Request{Config: config.Repo{Name: "api"}}, site{"index.html": "x"})
	e.wantErr(err, 400, "invalid_name")
}

func TestRejectedDeploymentKeepsProjectState(t *testing.T) {
	e := newEnv(t, "limits:\n  max_file_size: 10B\n")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	req := deploy.Request{Config: config.Repo{Name: "handbook"}}

	_, err := e.deploy(e.mint("acme/docs", "refs/heads/feature"), req, site{"index.html": "original"})
	e.wantErr(err, http.StatusForbidden, "not_production_branch")
	e.wantErr(e.call("GET", "/api/v1/projects/handbook", admin, nil, nil), http.StatusNotFound, "project_not_found")

	token := e.mint("acme/docs", main)
	largeSite := site{"index.html": strings.Repeat("x", 11)}
	_, err = e.deploy(token, req, largeSite)
	e.wantErr(err, http.StatusRequestEntityTooLarge, "file_too_large")
	e.wantErr(e.call("GET", "/api/v1/projects/handbook", admin, nil, nil), http.StatusNotFound, "project_not_found")

	e.mustDeploy(token, deploy.Request{}, site{"index.html": "original"})
	_, err = e.deploy(token, req, largeSite)
	e.wantErr(err, http.StatusRequestEntityTooLarge, "file_too_large")
	if code, got := e.body(docs, "/"); code != http.StatusOK || got != "original" {
		t.Fatalf("production after rejected rename: %d %q", code, got)
	}
	e.wantErr(e.call("GET", "/api/v1/projects/handbook", admin, nil, nil), http.StatusNotFound, "project_not_found")
}

func TestRecreatedPreviewUsesCurrentConfig(t *testing.T) {
	e := newEnv(t, "")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	token := e.mint("acme/docs", pr(5))
	first := e.mustDeploy(token, deploy.Request{Config: config.Repo{SPA: true}}, site{"index.html": "old"})
	host := "pr-5." + docs
	if code, _ := e.body(host, "/route"); code != http.StatusOK {
		t.Fatalf("expected SPA fallback, got %d", code)
	}
	e.must(e.call("DELETE", "/api/v1/projects/_/previews/5", token, nil, nil))
	second := e.mustDeploy(token, deploy.Request{}, site{"index.html": "new"})
	if second.DeploymentID <= first.DeploymentID {
		t.Fatalf("deployment ID did not advance: %d after %d", second.DeploymentID, first.DeploymentID)
	}
	if code, _ := e.body(host, "/route"); code != http.StatusNotFound {
		t.Fatalf("expected the new preview to return 404, got %d", code)
	}
}

func TestCustomDomains(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	cfg := config.Repo{Domain: "docs.example.org"}

	// Without DNS, the domain is pending and doesn't serve.
	res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{Config: cfg}, site{"index.html": "docs"})
	if len(res.Warnings) == 0 {
		t.Fatalf("expected a DNS warning, got %+v", res)
	}
	if code, _ := e.body("docs.example.org", "/"); code != 404 {
		t.Fatalf("unverified domain serves: %d", code)
	}
	tlsAsk := func(domain string) int {
		rec := httptest.NewRecorder()
		e.srv.Internal.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tls/ask?domain="+domain, nil))
		return rec.Code
	}
	if c := tlsAsk("docs.example.org"); c == 200 {
		t.Fatal("tls ask approved an unverified domain")
	}

	// CNAME → verified on recheck.
	e.dns.setCNAME("docs.example.org", docs)
	var st struct{ Domain struct{ Verified bool } }
	e.must(e.call("POST", "/api/v1/projects/docs-acme/domain/recheck", alice, nil, &st))
	if !st.Domain.Verified {
		t.Fatal("domain not verified")
	}
	if code, body := e.body("docs.example.org", "/"); code != 200 || body != "docs" {
		t.Fatalf("custom domain: %d %q", code, body)
	}
	if code, body := e.body("DOCS.example.org.", "/"); code != 200 || body != "docs" {
		t.Fatalf("host normalisation: %d %q", code, body)
	}
	for _, d := range []string{"docs.example.org", docs, "pr-3." + docs} {
		if c := tlsAsk(d); c != 200 && d != "pr-3."+docs {
			t.Fatalf("tls ask %s = %d", d, c)
		}
	}
	if c := tlsAsk("evil.example.org"); c == 200 {
		t.Fatal("tls ask approved an unknown domain")
	}
	if c := tlsAsk("nope.pages.test"); c == 200 {
		t.Fatal("tls ask approved an unknown project")
	}

	// Another project can't claim a verified domain.
	e.enable(alice, "fakeforge/alice")
	res = e.mustDeploy(e.mint("alice/blog", main), deploy.Request{Config: cfg}, site{"index.html": "blog"})
	if !strings.Contains(strings.Join(res.Warnings, " "), "already verified by another project") {
		t.Fatalf("expected a conflict warning, got %+v", res.Warnings)
	}
	if _, body := e.body("docs.example.org", "/"); body != "docs" {
		t.Fatalf("second project took over the domain: %q", body)
	}

	// DNS removed: detached after detach_after.
	e.dns.clear("docs.example.org")
	ctx := context.Background()
	e.srv.Domains.RecheckAll(ctx)
	if code, _ := e.body("docs.example.org", "/"); code != 200 {
		t.Fatalf("domain detached too early: %d", code)
	}
	e.clock.Advance(3 * 24 * time.Hour)
	e.srv.Domains.RecheckAll(ctx)
	if code, _ := e.body("docs.example.org", "/"); code != 404 {
		t.Fatalf("domain still serves after detach: %d", code)
	}

	// TXT + A records also verify.
	e.dns.mu.Lock()
	e.dns.txt["_forge-pages.docs.example.org"] = []string{"docs-acme"}
	e.dns.ips["docs.example.org"] = []string{"203.0.113.10"}
	e.dns.mu.Unlock()
	e.mustDeploy(e.mint("acme/docs", main), deploy.Request{Config: cfg}, site{"index.html": "docs"})
	if code, _ := e.body("docs.example.org", "/"); code != 200 {
		t.Fatalf("TXT verification: %d", code)
	}
}

func TestRetentionGCAndRollback(t *testing.T) {
	e := newEnv(t, "production:\n  keep_deployments: 2\npreviews:\n  ttl: 7d\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	var ids []int64
	for i := range 4 {
		res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": fmt.Sprint("v", i)})
		ids = append(ids, res.DeploymentID)
	}
	type dep struct {
		ID          int64
		Environment string
		Status      string
	}
	var deps []dep
	e.must(e.call("GET", "/api/v1/projects/docs-acme/deployments", alice, nil, &deps))
	if len(deps) != 2 || deps[0].ID != ids[3] || deps[1].ID != ids[2] {
		t.Fatalf("retention kept %+v", deps)
	}

	// Rollback to the previous deployment, then roll forward again explicitly.
	e.must(e.call("POST", "/api/v1/projects/docs-acme/rollback", alice, map[string]any{}, nil))
	if _, body := e.body(docs, "/"); body != "v2" {
		t.Fatalf("after rollback: %q", body)
	}
	e.must(e.call("POST", "/api/v1/projects/docs-acme/rollback", alice, map[string]any{"deployment_id": ids[3]}, nil))
	if _, body := e.body(docs, "/"); body != "v3" {
		t.Fatalf("after roll forward: %q", body)
	}
	e.wantErr(e.call("POST", "/api/v1/projects/docs-acme/rollback", alice, map[string]any{"deployment_id": ids[0]}, nil), 404, "deployment_not_found")

	// A preview keeps only its latest deployment, and expires after the TTL.
	e.mustDeploy(e.mint("acme/docs", pr(8)), deploy.Request{}, site{"index.html": "a"})
	e.mustDeploy(e.mint("acme/docs", pr(8)), deploy.Request{}, site{"index.html": "b"})
	e.must(e.call("GET", "/api/v1/projects/docs-acme/deployments", alice, nil, &deps))
	n := 0
	for _, d := range deps {
		if d.Environment == "pr-8" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("preview kept %d deployments", n)
	}
	e.clock.Advance(8 * 24 * time.Hour)
	e.srv.Deploy.GC(context.Background())
	if code, _ := e.body("pr-8."+docs, "/"); code != 404 {
		t.Fatalf("expired preview still serves: %d", code)
	}
	if code, _ := e.body(docs, "/"); code != 200 {
		t.Fatalf("GC removed production: %d", code)
	}

	// Deleting the project removes the site.
	e.must(e.call("DELETE", "/api/v1/projects/docs-acme", alice, nil, nil))
	if code, _ := e.body(docs, "/"); code != 404 {
		t.Fatalf("deleted project still serves: %d", code)
	}
}

func TestUploadLimits(t *testing.T) {
	e := newEnv(t, "limits:\n  max_files: 3\n  max_file_size: 10B\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	_, err := e.deploy(e.mint("acme/docs", main), deploy.Request{}, site{"a": "1", "b": "2", "c": "3", "d": "4"})
	e.wantErr(err, 413, "too_many_files")
	_, err = e.deploy(e.mint("acme/docs", main), deploy.Request{}, site{"a": strings.Repeat("x", 11)})
	e.wantErr(err, 413, "file_too_large")
	_, err = e.deploy(e.mint("acme/docs", main), deploy.Request{Config: config.Repo{Redirects: []config.Redirect{{From: "nope", To: "/"}}}}, site{"a": "1"})
	e.wantErr(err, 400, "invalid_config")
	// A failed deploy leaves no project behind and nothing serving.
	if code, _ := e.body(docs, "/a"); code != 404 {
		t.Fatalf("failed deploy serves: %d", code)
	}
}

func TestNamespaceDisable(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "x"})
	e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme", alice, nil, nil))
	_, err := e.deploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "y"})
	e.wantErr(err, 403, "namespace_not_enabled")
	if code, _ := e.body(docs, "/"); code != 200 {
		t.Fatalf("disabling should keep existing sites: %d", code)
	}
	e.enable(alice, "fakeforge/acme")
	e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme?delete_projects=true", alice, nil, nil))
	if code, _ := e.body(docs, "/"); code != 404 {
		t.Fatalf("--delete-projects kept the site: %d", code)
	}
}

// Forgejo 15 tokens carry no IDs; the server resolves the repository anonymously by path, which
// only works for public repositories.
func TestForgejoTokensResolveByPath(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	forgejo := func(o *fakeforge.MintOptions) { o.Shape = "forgejo" }
	res := e.mustDeploy(e.mint("acme/docs", main, forgejo), deploy.Request{}, site{"index.html": "fj"})
	if res.Project != "docs-acme" {
		t.Fatalf("%+v", res)
	}
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	bob := e.mustLogin("bob", inv.Code)
	e.enable(bob, "fakeforge/bob")
	_, err := e.deploy(e.mint("bob/notes", main, forgejo), deploy.Request{}, site{"index.html": "x"})
	e.wantErr(err, 401, "invalid_token")
	if !strings.Contains(err.Hint, "deploy token") {
		t.Fatalf("hint %q", err.Hint)
	}
	// Renaming a repository on the forge moves the identity with it (the project stays bound by ID).
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Name = "handbook"
			}
		}
	})
	res = e.mustDeploy(e.mint("acme/handbook", main, forgejo), deploy.Request{}, site{"index.html": "renamed"})
	if res.Project != "docs-acme" {
		t.Fatalf("a renamed repo should keep its project, got %+v", res)
	}
}

func TestBackup(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "backed up"})
	dir := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(context.Background(), e.cfg, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "forge-pages.db")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "deployments", fmt.Sprint(res.DeploymentID), "index.html"))
	if err != nil || string(b) != "backed up" {
		t.Fatalf("deployment files: %q %v", b, err)
	}
	if err := server.Backup(context.Background(), e.cfg, dir); err == nil {
		t.Fatal("backup overwrote an existing snapshot")
	}
}

func TestBackupFailsIfPublishedFilesAreMissing(t *testing.T) {
	e := newEnv(t, "")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), deploy.Request{}, site{"index.html": "backed up"})
	src := filepath.Join(e.cfg.DataDir, "deployments", fmt.Sprint(res.DeploymentID))
	if err := os.Rename(src, src+".hold"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(context.Background(), e.cfg, dir); err == nil {
		t.Fatal("backup succeeded with missing files")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed backup left files in the destination: %v, %v", entries, err)
	}
	if err := os.Rename(src+".hold", src); err != nil {
		t.Fatal(err)
	}
	if err := server.Backup(context.Background(), e.cfg, dir); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}
