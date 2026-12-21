package server_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Collections are paged after authorization (spec 13.2): totals never count hidden rows, and the
// CLI's aggregate equals the union of the individual pages.
func TestCollectionPaging(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "docs"})
	session := map[string]string{}
	for _, u := range []string{"bob", "dave"} {
		var inv apitypes.Invite
		e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	e.enable(session["bob"], "fakeforge/bob")
	e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "private"})

	type page[T any] struct {
		Items    []T
		Page     int
		PageSize int `json:"page_size"`
		Total    int
	}
	var projects page[apitypes.Project]
	for _, c := range []struct {
		who, query string
		total      int
	}{
		{"bob", "", 2},
		{"bob", "q=NOTES", 1},
		// dave can't read bob's private repository: neither its row nor the total reveals it.
		{"dave", "", 1},
		{"dave", "q=notes", 0},
		{"dave", "namespace=fakeforge/bob", 0},
		{"dave", "forge=fakeforge&namespace=fakeforge/acme", 1},
	} {
		e.must(e.call("GET", "/api/v1/projects?"+c.query, session[c.who], nil, &projects))
		if projects.Total != c.total || len(projects.Items) != c.total {
			t.Errorf("%s %q: %d of %d projects, want %d", c.who, c.query, len(projects.Items), projects.Total, c.total)
		}
		for _, p := range projects.Items {
			if c.who == "dave" && p.Name == "notes" {
				t.Fatal("dave sees bob's private project")
			}
		}
	}
	e.must(e.call("GET", "/api/v1/projects?page=4", session["dave"], nil, &projects))
	if projects.Total != 1 || projects.Items == nil || len(projects.Items) != 0 {
		t.Fatalf("beyond the last page: %+v", projects)
	}
	// Access granted on the forge reaches the list once the permission cache expires.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "notes" {
				if s.Repos[i].Permissions == nil {
					s.Repos[i].Permissions = map[string]string{}
				}
				s.Repos[i].Permissions["dave"] = "read"
			}
		}
	})
	e.clock.Advance(61 * time.Second)
	e.must(e.call("GET", "/api/v1/projects?q=notes", session["dave"], nil, &projects))
	if projects.Total != 1 || len(projects.Items) != 1 {
		t.Fatalf("after the forge granted access: %+v", projects)
	}

	// Many invites created at the same instant: the ID breaks the tie, in the requested order.
	const extra = 110
	for range extra {
		e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, nil))
	}
	const invites = extra + 2
	var invitePage page[apitypes.Invite]
	e.must(e.call("GET", apitypes.InvitesPath+"?page=99", alice, nil, &invitePage))
	if invitePage.Total != invites || invitePage.Items == nil || len(invitePage.Items) != 0 {
		t.Fatalf("beyond the last page: %d items of %d", len(invitePage.Items), invitePage.Total)
	}
	e.must(e.call("GET", apitypes.InvitesPath+"?q=redeemed", alice, nil, &invitePage))
	if invitePage.Total != 2 {
		t.Fatalf("redeemed invites: %d", invitePage.Total)
	}
	e.must(e.call("GET", apitypes.InvitesPath+"?sort=id&order=asc&page_size=100&page=2", alice, nil, &invitePage))
	if invitePage.Total != invites || len(invitePage.Items) != invites-100 || invitePage.Items[0].ID != 101 {
		t.Fatalf("second page: %d items of %d, first %d", len(invitePage.Items), invitePage.Total, invitePage.Items[0].ID)
	}
	e.wantErr(e.call("GET", apitypes.InvitesPath+"?sort=role", alice, nil, nil), 400, "invalid_pagination")
	e.wantErr(e.call("GET", apitypes.InvitesPath, session["bob"], nil, nil), 403, "admin_required")

	vars := e.loggedInVars(alice)
	ids := func(args ...string) []int64 {
		t.Helper()
		out, errOut, err := e.runCLI(vars, append([]string{"invite", "list", "--json"}, args...)...)
		if err != nil {
			t.Fatalf("invite list %v: %v\n%s", args, err, errOut)
		}
		var items []apitypes.Invite
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			t.Fatalf("invite list %v: %v\n%s", args, err, out)
		}
		var got []int64
		for _, i := range items {
			got = append(got, i.ID)
		}
		return got
	}
	all := ids()
	if len(all) != invites || !slices.IsSortedFunc(all, func(a, b int64) int { return int(b - a) }) {
		t.Fatalf("aggregate: %d invites, newest first: %v", len(all), all)
	}
	var union []int64
	for n := 1; ; n++ {
		one := ids("--page", fmt.Sprint(n), "--page-size", "25")
		if len(one) == 0 {
			break
		}
		union = append(union, one...)
	}
	if !slices.Equal(all, union) {
		t.Fatalf("aggregate %v differs from the union of pages %v", all, union)
	}

	// Accounts and namespaces are paged in the database with the same parameters.
	var users page[apitypes.User]
	e.must(e.call("GET", apitypes.UsersPath+"?sort=name&order=desc", alice, nil, &users))
	if users.Total != 3 || users.Items[0].Name != "dave" || users.Items[2].Name != "alice" {
		t.Fatalf("users by name: %+v", users)
	}
	e.must(e.call("GET", apitypes.UsersPath+"?q=fakeforge/bo", alice, nil, &users))
	if users.Total != 1 || users.Items[0].Name != "bob" || len(users.Items[0].Identities) != 1 {
		t.Fatalf("users by identity: %+v", users)
	}
	var namespaces page[apitypes.Namespace]
	e.must(e.call("GET", apitypes.NamespacesPath+"?page_size=1&page=2", session["dave"], nil, &namespaces))
	if namespaces.Total != 4 || len(namespaces.Items) != 1 {
		t.Fatalf("namespaces: %+v", namespaces)
	}
	e.must(e.call("GET", apitypes.NamespacesPath+"?q=acme", session["dave"], nil, &namespaces))
	if namespaces.Total != 1 || namespaces.Items[0].MemberCount != 1 || namespaces.Items[0].Capabilities.Delete {
		t.Fatalf("acme for dave: %+v", namespaces)
	}
	e.must(e.call("GET", apitypes.NamespacesPath+"?q=acme", alice, nil, &namespaces))
	if !namespaces.Items[0].Capabilities.Delete {
		t.Fatal("admin can't disable acme")
	}
	e.must(e.call("GET", apitypes.NamespacesPath+"?q=fakeforge/bob", session["bob"], nil, &namespaces))
	if namespaces.Total != 1 || !namespaces.Items[0].Capabilities.Delete {
		t.Fatalf("bob's own namespace: %+v", namespaces)
	}
}
