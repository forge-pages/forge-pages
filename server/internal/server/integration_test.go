package server_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/server"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

const (
	docs = "docs.pages.test"
	spa  = "spa.pages.test"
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

	_, err := e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 403, "namespace_not_enabled")

	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{CommitSHA: "abc"}, site1)
	if res.Project != "docs" || res.Environment != "production" || res.URL != e.siteURL(docs) {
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
	res = e.mustDeploy(e.mint("acme/docs", pr(5)), apitypes.DeployRequest{}, site{"index.html": "preview"})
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
	_, err = e.deploy(e.mint("acme/docs", pr(5)), apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site1)
	e.wantErr(err, 403, "production_from_pr")
	_, err = e.deploy(e.mint("acme/docs", pr(5)), apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 6}, site1)
	e.wantErr(err, 403, "preview_mismatch")
	_, err = e.deploy(e.mint("acme/docs", "refs/heads/feature"), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 403, "not_production_branch")
	_, err = e.deploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 403, "namespace_not_enabled")
	_, err = e.deploy(e.mint("acme/docs", main, func(o *fakeforge.MintOptions) { o.Audience = "https://elsewhere" }), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 401, "invalid_token")
	_, err = e.deploy(e.mint("acme/docs", main, func(o *fakeforge.MintOptions) { o.Age = time.Hour }), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 401, "invalid_token")
	_, err = e.deploy("fp_nope", apitypes.DeployRequest{}, site1)
	e.wantErr(err, 401, "invalid_token")

	// Changing the production branch (repo admin) moves production.
	e.must(e.call("PATCH", "/api/v1/projects/docs", alice, map[string]string{"production_branch": "release"}, nil))
	_, err = e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site1)
	e.wantErr(err, 403, "not_production_branch")
	e.mustDeploy(e.mint("acme/docs", "refs/heads/release"), apitypes.DeployRequest{}, site1)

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
			res := e.mustDeploy(e.mint("acme/spa", main, func(o *fakeforge.MintOptions) { o.Shape = shape }), apitypes.DeployRequest{}, site{"index.html": shape})
			if res.Project != "spa" || res.Environment != "production" {
				t.Fatalf("%+v", res)
			}
			ref := pr(3)
			if shape == "gitlab" {
				mr := e.mint("acme/spa", main, func(o *fakeforge.MintOptions) {
					o.Shape, o.PipelineSource = shape, "merge_request_event"
				})
				_, err := e.deploy(mr, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "mr"})
				e.wantErr(err, 403, "production_from_pr")

				ref = "refs/heads/feature" // GitLab MR pipelines run on the source branch
			}
			res = e.mustDeploy(e.mint("acme/spa", ref, func(o *fakeforge.MintOptions) {
				o.Shape = shape
				o.PipelineSource = "merge_request_event"
			}), apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 3}, site{"index.html": "pr"})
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
	cfg := repoconfig.Repo{
		SPA: true, CleanURLs: &cleanOff, NotFound: "404.html",
		Redirects: []repoconfig.Redirect{{From: "/blog/*", To: "/posts/:splat", Status: 302}},
		Headers:   []repoconfig.HeaderRule{{For: "/assets/*", Set: map[string]string{"Cache-Control": "immutable"}}},
	}
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{Config: cfg}, site{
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

	// Invites show their creator and redeemer by name.
	var invs []struct {
		CreatedByName  string `json:"created_by_name"`
		RedeemedByName string `json:"redeemed_by_name"`
	}
	e.must(e.call("GET", "/api/v1/invites", alice, nil, &invs))
	if len(invs) != 1 || invs[0].CreatedByName != "alice" || invs[0].RedeemedByName != "bob" {
		t.Fatalf("invites %+v", invs)
	}

	// Admins rename accounts; logging in again keeps the name.
	var acc struct{ Name, Role string }
	e.must(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), alice, map[string]string{"name": "  Bob Builder "}, &acc))
	if acc.Name != "Bob Builder" || acc.Role != "member" {
		t.Fatalf("renamed %+v", acc)
	}
	e.wantErr(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), alice, map[string]string{"name": " "}, nil), 400, "invalid_name")
	e.wantErr(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), alice, map[string]string{"name": strings.Repeat("x", 65)}, nil), 400, "invalid_name")
	e.wantErr(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), alice, map[string]any{}, nil), 400, "nothing_to_change")
	e.wantErr(e.call("PATCH", fmt.Sprintf("/api/v1/users/%d", bobID), bob, map[string]string{"name": "Me"}, nil), 403, "admin_required")
	e.wantErr(e.call("PATCH", "/api/v1/users/999", alice, map[string]string{"name": "Ghost"}, nil), 404, "user_not_found")
	e.mustLogin("bob", "")
	e.must(e.call("GET", "/api/v1/invites", alice, nil, &invs))
	if invs[0].RedeemedByName != "Bob Builder" {
		t.Fatalf("redeemed by %q after re-login", invs[0].RedeemedByName)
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
	head, err := http.Head(start.BrowserURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = head.Body.Close()
	if head.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD login start = %d", head.StatusCode)
	}
	e.ff.AutoApprove = "carol"
	resp, err := http.Get(start.BrowserURL) // follows: start → forge authorize → approve → callback
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback = %d", resp.StatusCode)
	}
	var res struct {
		Status       string
		SessionToken string `json:"session_token"`
		Account      struct{ Name, Role string }
	}
	browserURL, err := url.Parse(start.BrowserURL)
	if err != nil {
		t.Fatal(err)
	}
	e.wantErr(e.call("POST", "/api/v1/auth/poll", "", map[string]string{"request_id": browserURL.Query().Get("req")}, nil), 404, "login_expired")
	e.must(e.call("POST", "/api/v1/auth/poll", "", map[string]string{"request_id": start.RequestID}, &res))
	if res.Status != "confirmation_required" || res.SessionToken != "" {
		t.Fatalf("login was completed before confirmation: %+v", res)
	}
	if count, err := e.srv.Store.CountAccounts(context.Background()); err != nil || count != 0 {
		t.Fatalf("callback created an account before confirmation: count %d, err %v", count, err)
	}
	_, tail, _ := strings.Cut(string(page), "<code>")
	code, _, _ := strings.Cut(tail, "</code>")
	poll := map[string]string{"request_id": start.RequestID, "confirmation_code": code}
	e.must(e.call("POST", "/api/v1/auth/poll", "", poll, &res))
	if res.Status != "done" || res.Account.Name != "carol" || res.Account.Role != "admin" {
		t.Fatalf("%+v", res)
	}
	e.wantErr(e.call("POST", "/api/v1/auth/poll", "", poll, nil), 404, "login_expired")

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

func TestLoginRequestLimits(t *testing.T) {
	e := newEnv(t, "")
	for _, tc := range []struct {
		length int
		status int
		code   string
	}{{65, 400, "invite_invalid"}, {3000, 413, "request_too_large"}} {
		e.wantErr(e.call("POST", "/api/v1/auth/device", "", map[string]string{"mode": "browser", "invite": strings.Repeat("a", tc.length)}, nil), tc.status, tc.code)
	}
	var rows int
	if err := e.srv.Store.DB.QueryRow("SELECT COUNT(*) FROM login_requests").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rejected requests persisted: %d rows, err %v", rows, err)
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

// An account may link several users of the same forge, and may do what any of them may do.
func TestSeveralIdentitiesOnOneForge(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	e.ff.UpdateState(func(st *fakeforge.State) {
		st.Orgs = append(st.Orgs, fakeforge.Org{ID: 101, Login: "beta", Owners: []string{"bob"}})
	})
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	carol := e.mustLogin("carol", inv.Code)

	// On her own, carol (a member) can only read acme/spa, and isn't an owner of beta.
	spaPatch := map[string]string{"production_branch": "release"}
	e.wantErr(e.call("PATCH", "/api/v1/projects/spa", carol, spaPatch, nil), 403, "forbidden")
	e.wantErr(e.call("POST", "/api/v1/namespaces", carol, map[string]string{"namespace": "fakeforge/beta"}, nil), 403, "not_namespace_admin")

	// Linking keeps the session: no new one is issued.
	var start struct {
		RequestID string `json:"request_id"`
		UserCode  string `json:"user_code"`
	}
	e.must(e.call("POST", "/api/v1/auth/device", carol, map[string]string{"forge": "fakeforge"}, &start))
	if err := e.ff.ApproveDevice(start.UserCode, "bob"); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(3 * time.Second)
	var res struct {
		Status       string `json:"status"`
		SessionToken string `json:"session_token"`
		Linked       bool   `json:"linked"`
		Account      struct{ Name string }
	}
	e.must(e.call("POST", "/api/v1/auth/poll", "", map[string]string{"request_id": start.RequestID}, &res))
	if res.Status != "done" || !res.Linked || res.SessionToken != "" || res.Account.Name != "carol" {
		t.Fatalf("link poll %+v", res)
	}
	var me struct {
		Identities []struct {
			ID       int64
			Username string
		}
	}
	e.must(e.call("GET", "/api/v1/me", carol, nil, &me))
	if len(me.Identities) != 2 || me.Identities[0].Username != "carol" || me.Identities[1].Username != "bob" {
		t.Fatalf("identities %+v", me.Identities)
	}

	// Now she has bob's access as well as her own.
	e.must(e.call("PATCH", "/api/v1/projects/spa", carol, spaPatch, nil))
	e.enable(carol, "fakeforge/beta")
	var nss []struct {
		Namespace     string
		EnabledByName string `json:"enabled_by_name"`
	}
	e.must(e.call("GET", "/api/v1/namespaces", carol, nil, &nss))
	for _, n := range nss {
		if n.Namespace == "fakeforge/beta" && n.EnabledByName != "carol" {
			t.Fatalf("beta enabled by %q", n.EnabledByName)
		}
	}
	e.must(e.call("POST", "/api/v1/projects/"+url.PathEscape("fakeforge/bob/notes")+"/tokens", carol, map[string]any{}, nil))
	e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "n"}) // bob's namespace was enabled by the link
	var ps []struct{ Name string }
	e.must(e.call("GET", "/api/v1/projects", carol, nil, &ps))
	if len(ps) != 2 {
		t.Fatalf("projects %+v", ps)
	}

	// Logging in as either user reaches the same account.
	bob := e.mustLogin("bob", "")
	var who struct{ Account struct{ Name string } }
	e.must(e.call("GET", "/api/v1/me", bob, nil, &who))
	if who.Account.Name != "carol" {
		t.Fatalf("bob logged in to %q", who.Account.Name)
	}

	// Logging out of every session drops the stored forge tokens. Logging back in as carol alone
	// leaves bob's identity without a token: rather than "forbidden", she's told to log in as bob.
	e.must(e.call("POST", "/api/v1/auth/logout", carol, nil, nil))
	e.must(e.call("POST", "/api/v1/auth/logout", bob, nil, nil))
	carol = e.mustLogin("carol", "")
	e.wantErr(e.call("PATCH", "/api/v1/projects/spa", carol, spaPatch, nil), 401, "forge_token_missing")
	e.wantErr(e.call("GET", "/api/v1/projects/notes", carol, nil, nil), 401, "forge_token_missing")
	_, err := e.loginAs("bob", "", carol) // logging in as bob again restores his token
	e.must(err)
	e.must(e.call("PATCH", "/api/v1/projects/spa", carol, spaPatch, nil))

	// Only your own identities can be unlinked, and never the last one.
	e.must(e.call("GET", "/api/v1/me", alice, nil, &me))
	e.wantErr(e.call("DELETE", fmt.Sprintf("/api/v1/me/identities/%d", me.Identities[0].ID), carol, nil, nil), 404, "identity_not_found")
	e.must(e.call("GET", "/api/v1/me", carol, nil, &me))
	vars := e.loggedInVars(carol)
	if _, _, err := e.runCLI(vars, "unlink", "fakeforge/nobody"); err == nil || !strings.Contains(err.Error(), "fakeforge/carol, fakeforge/bob") {
		t.Fatalf("unlink of an unknown identity: %v", err)
	}
	if out, errOut, err := e.runCLI(vars, "unlink", "FakeForge/Bob"); err != nil || !strings.Contains(out, "Unlinked fakeforge/bob from carol") {
		t.Fatalf("unlink: %v\n%s%s", err, out, errOut)
	}
	e.wantErr(e.call("DELETE", fmt.Sprintf("/api/v1/me/identities/%d", me.Identities[0].ID), carol, nil, nil), 409, "last_identity")

	// Unlinked, bob's access is gone at once, and logging in as bob needs an invite again.
	e.wantErr(e.call("PATCH", "/api/v1/projects/spa", carol, spaPatch, nil), 403, "forbidden")
	e.must(e.call("GET", "/api/v1/projects", carol, nil, &ps))
	if len(ps) != 1 {
		t.Fatalf("projects after unlink %+v", ps)
	}
	_, err = e.login("bob", "")
	e.wantErr(err, 403, "not_invited")
	// bob's personal namespace went with the identity that was its member.
	_, err = e.deploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "n"})
	e.wantErr(err, 403, "namespace_not_enabled")
}

// Permissions are checked live on the forge (spec 2.4).
func TestPermissionMatrix(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "1"})
	latest := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "2"})
	e.mustDeploy(e.mint("acme/docs", pr(4)), apitypes.DeployRequest{}, site{"index.html": "p"})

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
	e.wantErr(e.call("DELETE", "/api/v1/projects/docs/previews/4", session["carol"], nil, nil), 403, "forbidden")
	e.wantErr(e.call("POST", "/api/v1/projects/docs/rollback", session["carol"], map[string]any{}, nil), 403, "forbidden")
	e.must(e.call("POST", "/api/v1/projects/docs/rollback", session["bob"], map[string]any{}, nil))
	e.wantErr(e.call("PATCH", "/api/v1/projects/docs", session["bob"], map[string]string{"production_branch": "x"}, nil), 403, "forbidden")
	e.wantErr(e.call("POST", "/api/v1/projects/docs/tokens", session["bob"], map[string]any{}, nil), 403, "forbidden")
	e.wantErr(e.call("DELETE", "/api/v1/projects/docs", session["bob"], nil, nil), 403, "forbidden")
	e.must(e.call("DELETE", "/api/v1/projects/docs/previews/4", session["bob"], nil, nil))

	// Permission changes on the forge apply after the cache TTL.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["carol"] = "write"
			}
		}
	})
	e.clock.Advance(61 * time.Second)
	e.must(e.call("POST", "/api/v1/projects/docs/rollback", session["carol"], map[string]any{"deployment_id": latest.DeploymentID}, nil))

	// Private repos are invisible to outsiders; namespace admin is checked on the forge.
	e.wantErr(e.call("POST", "/api/v1/namespaces", session["carol"], map[string]string{"namespace": "fakeforge/bob"}, nil), 403, "not_namespace_admin")
	e.wantErr(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme", session["bob"], nil, nil), 403, "not_namespace_admin")
	e.must(e.call("POST", "/api/v1/namespaces", session["bob"], map[string]string{"namespace": "fakeforge/bob"}, nil))
	var projects []struct{ Name string }
	e.must(e.call("GET", "/api/v1/projects", session["dave"], nil, &projects))
	for _, p := range projects {
		if p.Name == "notes" {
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
	_, err := e.deploy(tok.Token, apitypes.DeployRequest{}, site{"index.html": "x"})
	e.wantErr(err, 403, "production_not_allowed")
	res := e.mustDeploy(tok.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 2}, site{"index.html": "x"})
	if res.Project != "spa" || res.Environment != "pr-2" {
		t.Fatalf("%+v", res)
	}

	var prod struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/spa/tokens", alice, map[string]any{"allow_production": true}, &prod))
	res = e.mustDeploy(prod.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "prod"})
	if res.Environment != "production" {
		t.Fatalf("%+v", res)
	}

	// Deploy tokens can't manage anything.
	e.wantErr(e.call("GET", "/api/v1/me", prod.Token, nil, nil), 403, "session_required")

	e.must(e.call("DELETE", fmt.Sprintf("/api/v1/tokens/%d", tok.ID), alice, nil, nil))
	_, err = e.deploy(tok.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 2}, site{"index.html": "x"})
	e.wantErr(err, 401, "invalid_token")

	// Expired tokens stop working.
	var short struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/spa/tokens", alice, map[string]any{"expires": "1d"}, &short))
	e.clock.Advance(25 * time.Hour)
	_, err = e.deploy(short.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 2}, site{"index.html": "x"})
	e.wantErr(err, 401, "invalid_token")
}

func TestDeployTokenChecksPrivateRepoWithCreatorLogin(t *testing.T) {
	e := newEnv(t, "")
	bob := e.mustLogin("bob", "")
	var tok struct{ Token string }
	path := "/api/v1/projects/" + url.PathEscape("fakeforge/bob/notes") + "/tokens"
	e.must(e.call("POST", path, bob, map[string]any{"allow_production": true}, &tok))
	res := e.mustDeploy(tok.Token, apitypes.DeployRequest{}, site{"index.html": "notes"})
	if res.Project != "notes" {
		t.Fatalf("unexpected project: %s", res.Project)
	}
}

func TestNameBindingAndConflicts(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.enable(alice, "fakeforge/alice")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Name: "handbook"}}, site{"index.html": "x"})
	if res.Project != "handbook" || res.URL != e.siteURL("handbook.pages.test") {
		t.Fatalf("%+v", res)
	}
	// Another repo can't take the name.
	_, err := e.deploy(e.mint("alice/blog", main), apitypes.DeployRequest{Config: repoconfig.Repo{Name: "handbook"}}, site{"index.html": "x"})
	e.wantErr(err, 409, "name_taken")
	// name: in a preview doesn't rename.
	res = e.mustDeploy(e.mint("acme/docs", pr(1)), apitypes.DeployRequest{Config: repoconfig.Repo{Name: "other"}}, site{"index.html": "x"})
	if res.Project != "handbook" || len(res.Warnings) == 0 {
		t.Fatalf("%+v", res)
	}
	// Reserved and invalid names are rejected.
	_, err = e.deploy(e.mint("alice/blog", main), apitypes.DeployRequest{Config: repoconfig.Repo{Name: "api"}}, site{"index.html": "x"})
	e.wantErr(err, 400, "invalid_name")
}

// The default name is the repo name; the owner is added only when that is taken or reserved (spec 4.2).
func TestDefaultNameFallsBackToOwner(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.enable(alice, "fakeforge/alice")
	e.ff.UpdateState(func(st *fakeforge.State) {
		st.Repos = append(st.Repos,
			fakeforge.Repo{ID: 2000, Owner: "alice", Name: "docs"},
			fakeforge.Repo{ID: 2001, Owner: "alice", Name: "api"})
	})
	for _, tt := range []struct{ repo, want string }{
		{"acme/docs", "docs"},
		{"alice/docs", "docs-alice"},
		{"alice/api", "api-alice"},
	} {
		res := e.mustDeploy(e.mint(tt.repo, main), apitypes.DeployRequest{}, site{"index.html": tt.repo})
		if res.Project != tt.want || res.URL != e.siteURL(tt.want+".pages.test") {
			t.Fatalf("%s: %+v", tt.repo, res)
		}
	}
	// The name stays bound to its project.
	res := e.mustDeploy(e.mint("alice/docs", main), apitypes.DeployRequest{}, site{"index.html": "again"})
	if res.Project != "docs-alice" {
		t.Fatalf("%+v", res)
	}
}

func TestRejectedDeploymentKeepsProjectState(t *testing.T) {
	e := newEnv(t, "limits:\n  max_file_size: 10B\n")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	req := apitypes.DeployRequest{Config: repoconfig.Repo{Name: "handbook"}}

	_, err := e.deploy(e.mint("acme/docs", "refs/heads/feature"), req, site{"index.html": "original"})
	e.wantErr(err, http.StatusForbidden, "not_production_branch")
	e.wantErr(e.call("GET", "/api/v1/projects/handbook", admin, nil, nil), http.StatusNotFound, "project_not_found")

	token := e.mint("acme/docs", main)
	largeSite := site{"index.html": strings.Repeat("x", 11)}
	_, err = e.deploy(token, req, largeSite)
	e.wantErr(err, http.StatusRequestEntityTooLarge, "file_too_large")
	e.wantErr(e.call("GET", "/api/v1/projects/handbook", admin, nil, nil), http.StatusNotFound, "project_not_found")

	e.mustDeploy(token, apitypes.DeployRequest{}, site{"index.html": "original"})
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
	first := e.mustDeploy(token, apitypes.DeployRequest{Config: repoconfig.Repo{SPA: true}}, site{"index.html": "old"})
	host := "pr-5." + docs
	if code, _ := e.body(host, "/route"); code != http.StatusOK {
		t.Fatalf("expected SPA fallback, got %d", code)
	}
	e.must(e.call("DELETE", "/api/v1/projects/_/previews/5", token, nil, nil))
	second := e.mustDeploy(token, apitypes.DeployRequest{}, site{"index.html": "new"})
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
	cfg := repoconfig.Repo{Domain: "docs.example.org"}

	// Without DNS, the domain is pending and doesn't serve.
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "docs"})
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

	// The CNAME routes the site but the claim still needs its own TXT challenge.
	e.dns.setCNAME("docs.example.org", docs)
	var st struct{ Domain apitypes.Domain }
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if st.Domain.Verified || st.Domain.TXTValue == "" {
		t.Fatalf("claim with only a CNAME: %+v", st.Domain)
	}
	challenge := st.Domain.TXTValue
	e.dns.mu.Lock()
	e.dns.txt[st.Domain.TXTRecord] = []string{challenge}
	e.dns.mu.Unlock()
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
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
	res = e.mustDeploy(e.mint("alice/blog", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "blog"})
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

	// TXT + A records also verify, but the prior claim's challenge cannot be reused.
	e.dns.mu.Lock()
	e.dns.txt["_forge-pages.docs.example.org"] = []string{challenge}
	e.dns.ips["docs.example.org"] = []string{"203.0.113.10"}
	e.dns.mu.Unlock()
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "docs"})
	e.must(e.call("GET", "/api/v1/projects/docs/domain", alice, nil, &st))
	if st.Domain.Verified || st.Domain.TXTValue == challenge {
		t.Fatalf("reattached domain reused its old verification: %+v", st.Domain)
	}
	e.dns.mu.Lock()
	e.dns.txt[st.Domain.TXTRecord] = []string{st.Domain.TXTValue}
	e.dns.mu.Unlock()
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if code, _ := e.body("docs.example.org", "/"); code != 200 {
		t.Fatalf("TXT verification: %d", code)
	}
}

func TestDomainCheckDoesNotUpdateReplacementClaim(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	p, err := e.srv.Store.CreateProject(ctx, db.CreateProjectParams{Forge: "fakeforge", ForgeRepoID: "42", Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := e.srv.Store.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "docs.example.org", Challenge: "first-claim"})
	if err != nil {
		t.Fatal(err)
	}
	e.dns.setCNAME(old.Domain, "docs.pages.test")
	e.dns.mu.Lock()
	e.dns.txt["_forge-pages."+old.Domain] = []string{old.Challenge}
	e.dns.mu.Unlock()
	if _, err := e.srv.Store.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "new.example.org", Challenge: "replacement-claim"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Domains.Check(ctx, p, old); err == nil {
		t.Fatal("an obsolete check should be rejected")
	} else if apiErr, ok := apierr.As(err); !ok || apiErr.Code != "domain_claim_changed" {
		t.Fatal(err)
	}
	if cur, err := e.srv.Store.GetProjectDomain(ctx, p.ID); err != nil || cur.Verified != 0 || cur.FailingSince != nil {
		t.Fatalf("replacement claim was updated: %+v, %v", cur, err)
	}
}

func TestRetentionGCAndRollback(t *testing.T) {
	e := newEnv(t, "production:\n  keep_deployments: 2\npreviews:\n  ttl: 7d\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	var ids []int64
	for i := range 4 {
		res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": fmt.Sprint("v", i)})
		ids = append(ids, res.DeploymentID)
	}
	type dep struct {
		ID          int64
		Environment string
		Status      string
	}
	var deps []dep
	e.must(e.call("GET", "/api/v1/projects/docs/deployments", alice, nil, &deps))
	if len(deps) != 2 || deps[0].ID != ids[3] || deps[1].ID != ids[2] {
		t.Fatalf("retention kept %+v", deps)
	}

	// Rollback to the previous deployment, then roll forward again explicitly.
	e.must(e.call("POST", "/api/v1/projects/docs/rollback", alice, map[string]any{}, nil))
	if _, body := e.body(docs, "/"); body != "v2" {
		t.Fatalf("after rollback: %q", body)
	}
	e.must(e.call("POST", "/api/v1/projects/docs/rollback", alice, map[string]any{"deployment_id": ids[3]}, nil))
	if _, body := e.body(docs, "/"); body != "v3" {
		t.Fatalf("after roll forward: %q", body)
	}
	e.wantErr(e.call("POST", "/api/v1/projects/docs/rollback", alice, map[string]any{"deployment_id": ids[0]}, nil), 404, "deployment_not_found")

	// A preview keeps only its latest deployment, and expires after the TTL.
	e.mustDeploy(e.mint("acme/docs", pr(8)), apitypes.DeployRequest{}, site{"index.html": "a"})
	e.mustDeploy(e.mint("acme/docs", pr(8)), apitypes.DeployRequest{}, site{"index.html": "b"})
	e.must(e.call("GET", "/api/v1/projects/docs/deployments", alice, nil, &deps))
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
	e.must(e.call("DELETE", "/api/v1/projects/docs", alice, nil, nil))
	if code, _ := e.body(docs, "/"); code != 404 {
		t.Fatalf("deleted project still serves: %d", code)
	}
}

func TestUploadLimits(t *testing.T) {
	e := newEnv(t, "limits:\n  max_files: 3\n  max_file_size: 10B\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	_, err := e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"a": "1", "b": "2", "c": "3", "d": "4"})
	e.wantErr(err, 413, "too_many_files")
	_, err = e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"a": strings.Repeat("x", 11)})
	e.wantErr(err, 413, "file_too_large")
	_, err = e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Redirects: []repoconfig.Redirect{{From: "nope", To: "/"}}}}, site{"a": "1"})
	e.wantErr(err, 400, "invalid_config")
	// A failed deploy leaves no project behind and nothing serving.
	if code, _ := e.body(docs, "/a"); code != 404 {
		t.Fatalf("failed deploy serves: %d", code)
	}
}

// An enabled namespace exists once and is shared by its members: the identities that proved they
// own it (ADR-0009).
func TestNamespaceMembership(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.ff.UpdateState(func(st *fakeforge.State) { st.Orgs[0].Owners = []string{"alice", "dave"} })
	session := map[string]string{}
	for _, u := range []string{"carol", "dave"} {
		var inv struct{ Code string }
		e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	carol, dave := session["carol"], session["dave"]
	acme := func(token string) apitypes.Namespace {
		t.Helper()
		var nss []apitypes.Namespace
		e.must(e.call("GET", apitypes.NamespacesPath, token, nil, &nss))
		for _, n := range nss {
			if n.Namespace == "fakeforge/acme" {
				return n
			}
		}
		return apitypes.Namespace{}
	}
	enable := func(token, want string) apitypes.Namespace {
		t.Helper()
		var n apitypes.Namespace
		e.must(e.call("POST", apitypes.NamespacesPath, token, map[string]string{"namespace": "fakeforge/acme"}, &n))
		if n.Result != want {
			t.Fatalf("enable result %q, want %q", n.Result, want)
		}
		return n
	}

	// The first owner enables it; another owner joins; enabling again changes nothing.
	enable(alice, apitypes.NamespaceEnabled)
	n := enable(dave, apitypes.NamespaceJoined)
	if n.EnabledByName != "alice" || n.MembersLabel() != "alice (fakeforge/alice), dave (fakeforge/dave)" {
		t.Fatalf("after join: enabled by %q, members %q", n.EnabledByName, n.MembersLabel())
	}
	enable(dave, apitypes.NamespaceAlreadyMember)
	e.wantErr(e.call("POST", apitypes.NamespacesPath, carol, map[string]string{"namespace": "fakeforge/acme"}, nil), 403, "not_namespace_admin")

	// A member who is no longer an owner on the forge is flagged once the cache expires.
	e.ff.UpdateState(func(st *fakeforge.State) { st.Orgs[0].Owners = []string{"alice"} })
	e.clock.Advance(61 * time.Second)
	if got := acme(carol).MembersLabel(); got != "alice (fakeforge/alice), dave (fakeforge/dave) ⚠ no longer owner" {
		t.Fatalf("members %q", got)
	}

	// Members leave; only admins remove other members.
	leave := "/api/v1/memberships/fakeforge/acme"
	var change apitypes.MembershipChange
	e.must(e.call("DELETE", leave, dave, nil, &change))
	if change.Members != 1 || change.Orphaned {
		t.Fatalf("dave left: %+v", change)
	}
	e.wantErr(e.call("DELETE", leave, dave, nil, nil), 409, "not_member")
	e.wantErr(e.call("DELETE", leave+"?identity=fakeforge/alice", dave, nil, nil), 403, "forbidden")
	e.wantErr(e.call("DELETE", leave+"?identity=fakeforge/dave", alice, nil, nil), 404, "member_not_found")

	// The last member can go: the namespace is orphaned but keeps deploying.
	e.must(e.call("DELETE", leave+"?identity=FakeForge/Alice", alice, nil, &change))
	if change.Members != 0 || !change.Orphaned {
		t.Fatalf("last member removed: %+v", change)
	}
	if got := acme(alice).MembersLabel(); got != "⚠ no members" {
		t.Fatalf("orphaned members %q", got)
	}
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	enable(alice, apitypes.NamespaceJoined) // an owner can adopt it again

	// Personal namespaces can't be left; they go with their identity.
	e.wantErr(e.call("DELETE", "/api/v1/memberships/fakeforge/alice", alice, nil, nil), 409, "personal_namespace")
	var users []struct {
		Name               string
		PersonalNamespaces []string `json:"personal_namespaces"`
	}
	e.must(e.call("GET", "/api/v1/users", alice, nil, &users))
	if len(users) != 3 || len(users[2].PersonalNamespaces) != 1 || users[2].PersonalNamespaces[0] != "fakeforge/dave" {
		t.Fatalf("users %+v", users)
	}
	e.must(e.call("DELETE", "/api/v1/memberships/fakeforge/carol?identity=fakeforge/carol", alice, nil, &change))
	if !change.Disabled {
		t.Fatalf("removing a personal namespace's member: %+v", change)
	}
	var me struct{ Account struct{ ID int64 } }
	e.must(e.call("GET", "/api/v1/me", dave, nil, &me))
	e.must(e.call("DELETE", fmt.Sprintf("/api/v1/users/%d", me.Account.ID), alice, nil, nil))
	var nss []apitypes.Namespace
	e.must(e.call("GET", apitypes.NamespacesPath, alice, nil, &nss))
	if len(nss) != 2 || nss[0].Namespace != "fakeforge/acme" || nss[1].Namespace != "fakeforge/alice" {
		t.Fatalf("namespaces after removals %+v", nss)
	}

	// The CLI shows members and what leaving did.
	vars := e.loggedInVars(alice)
	if out, errOut, err := e.runCLI(vars, "namespace", "list"); err != nil || !strings.Contains(out, "alice (fakeforge/alice)") {
		t.Fatalf("namespace list: %v\n%s%s", err, out, errOut)
	}
	if out, errOut, err := e.runCLI(vars, "namespace", "leave", "fakeforge/acme"); err != nil || !strings.Contains(out, "no members left") {
		t.Fatalf("namespace leave: %v\n%s%s", err, out, errOut)
	}
	if out, errOut, err := e.runCLI(vars, "namespace", "enable", "fakeforge/acme"); err != nil || !strings.Contains(out, "Joined fakeforge/acme") {
		t.Fatalf("namespace enable: %v\n%s%s", err, out, errOut)
	}
}

// A project follows its repository: a transfer is picked up by the next permission lookup, and
// the project then counts as part of the namespace it moved to (spec 2.4).
func TestProjectFollowsRepoTransfer(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	var tok struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/docs/tokens", alice, map[string]any{"allow_production": true}, &tok))
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	bob := e.mustLogin("bob", inv.Code)

	e.ff.UpdateState(func(st *fakeforge.State) {
		st.Orgs = append(st.Orgs, fakeforge.Org{ID: 102, Login: "globex", Owners: []string{"carol"}})
		for i := range st.Repos {
			if st.Repos[i].Name == "docs" {
				st.Repos[i].Owner = "globex"
			}
		}
	})
	_, err := e.deploy(tok.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "y"})
	e.wantErr(err, 403, "deploy_repo_transferred")
	// An admin can issue a replacement by the project's existing name before a display refresh.
	var replacement struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/docs/tokens", alice, map[string]any{"allow_production": true}, &replacement))
	_, err = e.deploy(replacement.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "y"})
	e.wantErr(err, 403, "namespace_not_enabled")
	e.clock.Advance(61 * time.Second)
	var p apitypes.Project
	e.must(e.call("GET", "/api/v1/projects/docs", bob, nil, &p))
	if p.Name != "docs" || p.Repo != "globex/docs" || p.Namespace != "fakeforge/globex" || p.NamespaceEnabled {
		t.Fatalf("transferred project %+v", p)
	}
	if p.Warning() != "⚠ fakeforge/globex not enabled" {
		t.Fatalf("warning %q", p.Warning())
	}
	// Refreshing display state does not rebind the token to the new owner.
	_, err = e.deploy(tok.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "y"})
	e.wantErr(err, 403, "deploy_repo_transferred")
	_, err = e.deploy(e.mint("globex/docs", main), apitypes.DeployRequest{}, site{"index.html": "y"})
	e.wantErr(err, 403, "namespace_not_enabled")
	// Deleting acme's projects leaves the moved project alone; it keeps serving.
	e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme?delete_projects=true", alice, nil, nil))
	if code, _ := e.body(docs, "/"); code != 200 {
		t.Fatalf("moved project was deleted with its old namespace: %d", code)
	}
}

func TestNamespaceDisable(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme", alice, nil, nil))
	_, err := e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "y"})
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
	res := e.mustDeploy(e.mint("acme/docs", main, forgejo), apitypes.DeployRequest{}, site{"index.html": "fj"})
	if res.Project != "docs" {
		t.Fatalf("%+v", res)
	}
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
	bob := e.mustLogin("bob", inv.Code)
	e.enable(bob, "fakeforge/bob")
	_, err := e.deploy(e.mint("bob/notes", main, forgejo), apitypes.DeployRequest{}, site{"index.html": "x"})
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
	res = e.mustDeploy(e.mint("acme/handbook", main, forgejo), apitypes.DeployRequest{}, site{"index.html": "renamed"})
	if res.Project != "docs" {
		t.Fatalf("a renamed repo should keep its project, got %+v", res)
	}
}

func TestBackup(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "backed up"})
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
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "backed up"})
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
