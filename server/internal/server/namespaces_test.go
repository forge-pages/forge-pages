package server_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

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
	acme := func(token string) memberedNamespace {
		t.Helper()
		var nss []memberedNamespace
		e.must(e.call("GET", apitypes.NamespacesPath, token, nil, &nss))
		for _, n := range nss {
			if n.Namespace.Namespace == "fakeforge/acme" {
				e.must(e.call("GET", "/api/v1/memberships?namespace=fakeforge%2Facme", token, nil, &n.Members))
				return n
			}
		}
		return memberedNamespace{}
	}
	enable := func(token, want string) memberedNamespace {
		t.Helper()
		var n memberedNamespace
		e.must(e.call("POST", apitypes.NamespacesPath, token, map[string]string{"namespace": "fakeforge/acme"}, &n))
		e.must(e.call("GET", "/api/v1/memberships?namespace=fakeforge%2Facme", token, nil, &n.Members))
		if n.Result != want {
			t.Fatalf("enable result %q, want %q", n.Result, want)
		}
		return n
	}

	// The first owner enables it; another owner joins; enabling again changes nothing.
	enable(alice, apitypes.NamespaceEnabled)
	n := enable(dave, apitypes.NamespaceJoined)
	if n.EnabledByName != "alice" || members(n) != "alice fakeforge/alice owner, dave fakeforge/dave owner" {
		t.Fatalf("after join: enabled by %q, members %q", n.EnabledByName, members(n))
	}
	enable(dave, apitypes.NamespaceAlreadyMember)
	e.wantErr(e.call("POST", apitypes.NamespacesPath, carol, map[string]string{"namespace": "fakeforge/acme"}, nil), 403, "not_namespace_admin")

	// A member who is no longer an owner on the forge is flagged once the cache expires.
	e.ff.UpdateState(func(st *fakeforge.State) { st.Orgs[0].Owners = []string{"alice"} })
	e.clock.Advance(61 * time.Second)
	if got := members(acme(carol)); got != "alice fakeforge/alice owner, dave fakeforge/dave not_owner" {
		t.Fatalf("members %q", got)
	}

	// One namespace says whether you are a member yourself.
	for token, want := range map[string]bool{dave: true, carol: false} {
		var one apitypes.Namespace
		e.must(e.call("GET", "/api/v1/namespaces/fakeforge/acme", token, nil, &one))
		if one.Member != want {
			t.Fatalf("member = %v, want %v", one.Member, want)
		}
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
	if got := members(acme(alice)); got != "" {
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
	if out, errOut, err := e.runCLI(vars, "namespace", "list"); err != nil || !strings.Contains(out, "1 member") {
		t.Fatalf("namespace list: %v\n%s%s", err, out, errOut)
	}
	if out, errOut, err := e.runCLI(vars, "namespace", "leave", "fakeforge/acme"); err != nil || !strings.Contains(out, "no members left") {
		t.Fatalf("namespace leave: %v\n%s%s", err, out, errOut)
	}
	if out, errOut, err := e.runCLI(vars, "namespace", "enable", "fakeforge/acme"); err != nil || !strings.Contains(out, "Joined fakeforge/acme") {
		t.Fatalf("namespace enable: %v\n%s%s", err, out, errOut)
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

func TestNamespaceDisableStopsAtVerifiedOwner(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.ff.UpdateState(func(st *fakeforge.State) { st.Orgs[0].Owners = []string{"alice", "dave"} })
	e.enable(alice, "fakeforge/acme")
	var invite apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, alice, map[string]any{}, &invite))
	carol := e.mustLogin("carol", invite.Code)
	_, linkErr := e.loginAs("dave", "", carol)
	e.must(linkErr)

	// Dave's identity was linked most recently, so the server checks it first. Carol still has a
	// stored token, but the fake forge rejects it.
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, carol, nil, &me))
	if len(me.Identities) != 2 || me.Identities[0].Username != "carol" || me.Identities[1].Username != "dave" {
		t.Fatalf("expected Carol and Dave's identities, got %+v", me.Identities)
	}
	stored, err := e.srv.Store.GetIdentityByID(t.Context(), me.Identities[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.srv.Store.UpdateIdentityTokens(t.Context(), db.UpdateIdentityTokensParams{
		ID: stored.ID, AccessToken: e.srv.Accounts.Box.Seal("revoked-fake-forge-token"), RefreshedFrom: stored.AccessToken,
	}); err != nil || n != 1 {
		t.Fatalf("stored %d tokens: %v", n, err)
	}
	e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme", carol, nil, nil))
}

// memberedNamespace is a namespace with its members, which the API lists apart.
type memberedNamespace struct {
	apitypes.Namespace
	Members []apitypes.NamespaceMember `json:"-"`
}

// members summarizes a namespace's members as "<account> <identity> <status>, …".
func members(n memberedNamespace) string {
	out := make([]string, len(n.Members))
	for i, m := range n.Members {
		out[i] = m.AccountName + " " + m.Identity + " " + m.Status
	}
	return strings.Join(out, ", ")
}
