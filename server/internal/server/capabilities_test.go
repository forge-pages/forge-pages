package server_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// allowed tells whether a request got past authorization: a success, or a failure for any reason
// but the caller's identity, role or permission (a request that fails later, e.g. on a bad body or
// the resource's state, was authorized).
func allowed(err *apiError) bool {
	if err == nil {
		return true
	}
	switch err.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return false
	case http.StatusNotFound:
		return err.Code != "project_not_found" // concealed
	}
	return true
}

// TestCapabilitiesMatchAuthorization checks every capability the API reports against what the
// matching action does for the same caller: the dashboard hides or shows actions by them.
func TestCapabilitiesMatchAuthorization(t *testing.T) {
	e := newEnv(t, "")
	// dave administers the instance (and so every project) but owns nothing on the forge. alice owns
	// acme, bob writes to acme/docs and carol reads it.
	s := map[string]string{"dave": e.mustLogin("dave", "")}
	for _, u := range []string{"alice", "bob", "carol"} {
		var inv apitypes.Invite
		e.must(e.call("POST", apitypes.InvitesPath, s["dave"], apitypes.InviteCreateRequest{}, &inv))
		s[u] = e.mustLogin(u, inv.Code)
	}
	e.enable(s["alice"], "fakeforge/acme")
	for _, body := range []string{"v1", "v2"} {
		e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{}}, site{"index.html": body})
	}
	e.mustDeploy(e.mint("acme/docs", pr(1)), apitypes.DeployRequest{}, site{"index.html": "preview"})
	var tok apitypes.ProjectToken
	e.must(e.call("POST", apitypes.ProjectTokensPath("docs"), s["alice"], map[string]any{}, &tok))
	actors := []string{"carol", "bob", "dave", "alice"} // whoever may delete goes last

	agree := func(who, what string, capability bool, err *apiError) {
		t.Helper()
		if got := allowed(err); got != capability {
			t.Errorf("%s: %s capability is %v, but the action was allowed=%v (%v)", who, what, capability, got, err)
		}
	}

	t.Run("project", func(t *testing.T) {
		for _, who := range actors {
			var p apitypes.Project
			if err := e.call("GET", "/api/v1/projects/docs", s[who], nil, &p); err != nil {
				if err.Code != "project_not_found" {
					t.Fatalf("%s: %v", who, err)
				}
				// Concealed: none of the actions may work either.
			}
			c := p.Capabilities
			agree(who, "update", c.Update, e.call("PATCH", "/api/v1/projects/docs", s[who], map[string]any{}, nil))
			agree(who, "manage_access", c.ManageAccess, e.call("PUT", "/api/v1/projects/docs/access/production", s[who], map[string]any{"mode": "bogus"}, nil))
			agree(who, "manage_tokens", c.ManageTokens, e.call("GET", apitypes.ProjectTokensPath("docs"), s[who], nil, nil))
			agree(who, "rollback", c.Rollback, e.call("POST", "/api/v1/projects/docs/rollback", s[who], apitypes.RollbackRequest{DeploymentID: 1 << 40}, nil))
			// Writers may deploy from CI while the namespace is enabled; CI deploys need no session.
			if c.Deploy != (p.NamespaceEnabled && (p.Permission == "write" || p.Permission == "admin")) {
				t.Errorf("%s: deploy capability %v", who, c.Deploy)
			}
		}
	})

	t.Run("deployments", func(t *testing.T) {
		for _, who := range actors {
			var ds []apitypes.Deployment
			if err := e.call("GET", "/api/v1/projects/docs/deployments", s[who], nil, &ds); err != nil {
				continue // concealed, see the project test
			}
			for _, d := range ds {
				var active apitypes.Project
				e.must(e.call("GET", "/api/v1/projects/docs", s["alice"], nil, &active))
				err := e.call("POST", "/api/v1/projects/docs/rollback", s[who], apitypes.RollbackRequest{DeploymentID: d.ID}, nil)
				// A state refusal (already active, not production) isn't an authorization failure,
				// but the capability must still say no.
				agree(who, fmt.Sprintf("deployment %d (%s, %s) rollback", d.ID, d.Environment, d.Status), d.Capabilities.Rollback, nilIfState(err))
				if err == nil { // put the active deployment back
					e.must(e.call("POST", "/api/v1/projects/docs/rollback", s["alice"], apitypes.RollbackRequest{DeploymentID: *active.ActiveDeployment}, nil))
				}
			}
		}
	})

	t.Run("previews", func(t *testing.T) {
		for _, who := range actors {
			var pvs []apitypes.Preview
			if err := e.call("GET", "/api/v1/projects/docs/previews", s[who], nil, &pvs); err != nil {
				continue
			}
			if len(pvs) != 1 {
				t.Fatalf("%s: previews %+v", who, pvs)
			}
			c := pvs[0].Capabilities
			agree(who, "preview manage_access", c.ManageAccess, e.call("PUT", "/api/v1/projects/docs/previews/1/access", s[who], map[string]any{"mode": "bogus"}, nil))
			// Deleting a preview that doesn't exist authorizes the same way without losing the row.
			agree(who, "preview delete", c.Delete, e.call("DELETE", "/api/v1/projects/docs/previews/99", s[who], nil, nil))
		}
	})

	t.Run("tokens", func(t *testing.T) {
		for _, who := range actors {
			var ts []apitypes.ProjectToken
			if err := e.call("GET", apitypes.ProjectTokensPath("docs"), s[who], nil, &ts); err != nil {
				// No list, no capability: nor may the caller revoke the token.
				agree(who, "token delete", false, e.call("DELETE", fmt.Sprintf("/api/v1/tokens/%d", tok.ID), s[who], nil, nil))
				continue
			}
			for _, x := range ts {
				agree(who, "token delete", x.Capabilities.Delete, e.call("DELETE", fmt.Sprintf("/api/v1/tokens/%d", x.ID), s[who], nil, nil))
			}
		}
	})

	t.Run("project delete", func(t *testing.T) {
		for _, who := range actors {
			var p apitypes.Project
			_ = e.call("GET", "/api/v1/projects/docs", s[who], nil, &p)
			agree(who, "delete", p.Capabilities.Delete, e.call("DELETE", "/api/v1/projects/docs", s[who], nil, nil))
		}
	})

	t.Run("members", func(t *testing.T) {
		// alice's own row too: removing a member is an admin action, leaving is separate.
		for _, who := range actors {
			var ms []apitypes.NamespaceMember
			e.must(e.call("GET", apitypes.MembershipsPath+"?namespace=fakeforge/acme", s[who], nil, &ms))
			if len(ms) != 1 {
				t.Fatalf("%s: members %+v", who, ms)
			}
			err := e.call("DELETE", apitypes.MemberPath("fakeforge/acme", ms[0].Identity), s[who], nil, nil)
			agree(who, ms[0].Identity+" remove", ms[0].Capabilities.Remove, err)
			if err == nil { // alice joins again
				e.enable(s["alice"], "fakeforge/acme")
			}
		}
	})

	t.Run("namespace", func(t *testing.T) {
		// alice leaves: she still owns acme on the forge, so she may disable it without being a member.
		e.must(e.call("DELETE", apitypes.MembershipPath("fakeforge/acme"), s["alice"], nil, nil))
		for _, who := range actors {
			var n apitypes.Namespace
			e.must(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), s[who], nil, &n))
			var list []apitypes.Namespace
			e.must(e.call("GET", apitypes.NamespacesPath+"?q=acme", s[who], nil, &list))
			if len(list) != 1 || list[0].Capabilities != n.Capabilities {
				t.Errorf("%s: list row %+v, single namespace %+v", who, list, n.Capabilities)
			}
			err := e.call("DELETE", apitypes.NamespacePath("fakeforge/acme", false), s[who], nil, nil)
			agree(who, "namespace delete", n.Capabilities.Delete, err)
			if err == nil { // enable it again, without alice as a member
				e.enable(s["alice"], "fakeforge/acme")
				e.must(e.call("DELETE", apitypes.MembershipPath("fakeforge/acme"), s["alice"], nil, nil))
			}
		}
	})

	t.Run("users", func(t *testing.T) {
		for _, who := range []string{"carol", "bob", "alice", "dave"} { // dave removes the others
			var us []apitypes.User
			if err := e.call("GET", apitypes.UsersPath, s[who], nil, &us); err != nil {
				e.wantErr(err, 403, "admin_required")
				continue
			}
			for _, u := range us {
				agree(who, u.Name+" update", u.Capabilities.Update, e.call("PATCH", apitypes.UserPath(u.ID), s[who], apitypes.UserPatch{Name: &u.Name}, nil))
			}
			for _, u := range us { // removals last: the sole admin can't go, anyone else can
				agree(who, u.Name+" delete", u.Capabilities.Delete, nilIfState(e.call("DELETE", apitypes.UserPath(u.ID), s[who], nil, nil)))
			}
		}
	})
}

// nilIfState turns a refusal because of the resource's state into an authorization failure, for
// capabilities that also cover the state (a deployment that is already active can't be rolled back
// to, the last admin can't be removed).
func nilIfState(err *apiError) *apiError {
	if err != nil && err.Status == http.StatusConflict {
		return &apiError{Status: http.StatusForbidden, Code: err.Code, Message: err.Message}
	}
	if err != nil && err.Code == "deployment_not_found" {
		return &apiError{Status: http.StatusForbidden, Code: err.Code, Message: err.Message}
	}
	return err
}

func TestGetNamespace(t *testing.T) {
	e := newEnv(t, "")
	dave := e.mustLogin("dave", "")
	var inv apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, dave, apitypes.InviteCreateRequest{}, &inv))
	alice := e.mustLogin("alice", inv.Code)
	e.enable(alice, "fakeforge/acme")
	// A nested GitLab-style group: the path keeps its slashes, each segment is escaped on its own.
	if _, err := e.srv.Store.UpsertNamespace(context.Background(), db.UpsertNamespaceParams{
		Forge: "fakeforge", ForgeNamespaceID: "777", Path: "acme/web team/ops", Kind: "org", EnabledAt: 1,
	}); err != nil {
		t.Fatal(err)
	}

	var n apitypes.Namespace
	e.must(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), alice, nil, &n))
	if n.Namespace != "fakeforge/acme" || n.Kind != "org" || n.MemberCount != 1 || n.EnabledByName != "alice" || !n.Capabilities.Delete {
		t.Fatalf("namespace %+v", n)
	}
	n = apitypes.Namespace{}
	e.must(e.call("GET", apitypes.NamespacePath("fakeforge/acme/web team/ops", false), dave, nil, &n))
	if n.Namespace != "fakeforge/acme/web team/ops" || n.Path != "acme/web team/ops" || n.MemberCount != 0 || !n.Capabilities.Delete {
		t.Fatalf("nested group %+v", n)
	}
	// alice may read it, but she doesn't administer the group on the forge.
	n = apitypes.Namespace{}
	e.must(e.call("GET", apitypes.NamespacePath("fakeforge/acme/web team/ops", false), alice, nil, &n))
	if n.Capabilities.Delete {
		t.Fatalf("alice may disable a group she doesn't administer: %+v", n)
	}
	e.wantErr(e.call("DELETE", apitypes.NamespacePath("fakeforge/acme/web team/ops", false), alice, nil, nil), 403, "not_namespace_admin")
	if got := apitypes.NamespacePath("fakeforge/acme/web team/ops", false); got != "/api/v1/namespaces/fakeforge/acme/web%20team/ops" {
		t.Fatalf("path %s", got)
	}
	n = apitypes.Namespace{}
	e.must(e.call("GET", "/api/v1/namespaces/FAKEFORGE/ACME", alice, nil, &n))
	if n.Namespace != "fakeforge/acme" {
		t.Fatalf("case-insensitive lookup %+v", n)
	}

	// Every signed-in person may read enabled namespaces; nothing else is found, and only people
	// with a session can ask.
	for _, path := range []string{"fakeforge/bob", "fakeforge/acme/web", "nowhere.example/acme"} {
		e.wantErr(e.call("GET", apitypes.NamespacePath(path, false), alice, nil, nil), 404, "namespace_not_found")
	}
	e.wantErr(e.call("GET", apitypes.NamespacePath("fakeforge", false), alice, nil, nil), 400, "invalid_namespace")
	e.wantErr(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), "", nil, nil), 401, "unauthenticated")
	e.wantErr(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), e.mint("acme/docs", main), nil, nil), 403, "session_required")
}
