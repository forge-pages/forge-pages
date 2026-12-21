package server_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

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

// List searches fold case beyond ASCII, in SQL like in memory (spec 13.2).
func TestSearchFoldsUnicodeCase(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	var me struct{ Account struct{ ID int64 } }
	e.must(e.call("GET", apitypes.MePath, alice, nil, &me))
	e.must(e.call("PATCH", apitypes.UserPath(me.Account.ID), alice, map[string]string{"name": "ÄRGER Ölmann"}, nil))
	e.must(e.call("POST", apitypes.InvitesPath, alice, map[string]any{}, nil))

	for _, q := range []string{"ärger", "ÖLMANN", "Ärger"} {
		var users wire.UserPage
		e.must(e.call("GET", apitypes.UsersPath+"?q="+url.QueryEscape(q), alice, nil, &users))
		if len(users.Items) != 1 || users.Total != 1 {
			t.Fatalf("users matching %q: %+v", q, users)
		}
		var invites wire.InvitePage
		e.must(e.call("GET", apitypes.InvitesPath+"?q="+url.QueryEscape(q), alice, nil, &invites))
		if len(invites.Items) != 1 || invites.Total != 1 {
			t.Fatalf("invites matching %q: %+v", q, invites)
		}
	}
}
