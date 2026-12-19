package server_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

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
	e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "private"})
	e.must(e.call("GET", "/api/v1/projects/notes", session["bob"], nil, nil))
	e.wantErr(e.call("GET", "/api/v1/projects/notes", "", nil, nil), 401, "unauthenticated")
	missing := e.call("GET", "/api/v1/projects/missing", session["dave"], nil, nil)
	e.wantErr(missing, 404, "project_not_found")
	for _, ref := range []string{"notes", url.PathEscape("fakeforge/bob/notes"), "missing"} {
		path := "/api/v1/projects/" + ref
		for _, denied := range []*apiError{
			e.call("GET", path, session["dave"], nil, nil),
			e.call("GET", path+"/tokens", session["dave"], nil, nil),
			e.call("POST", path+"/tokens", session["dave"], map[string]any{}, nil),
		} {
			e.wantErr(denied, 404, "project_not_found")
			if *denied != *missing {
				t.Errorf("project %q returned %+v, want %+v", ref, *denied, *missing)
			}
		}
	}
	var projects []struct{ Name string }
	e.must(e.call("GET", "/api/v1/projects", session["dave"], nil, &projects))
	for _, p := range projects {
		if p.Name == "notes" {
			t.Fatal("dave sees bob's private project")
		}
	}
}

func TestDeployTokensWithoutForgeIdentity(t *testing.T) {
	e := newEnv(t, "")
	bob := e.mustLogin("bob", "")
	e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "private"})
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", bob, map[string]any{}, &inv))
	dave := e.mustLogin("dave", inv.Code)
	// Model an account whose only identity belongs to a different forge.
	if _, err := e.srv.Store.DB.Exec("UPDATE forge_identities SET forge = 'other' WHERE username = 'dave'"); err != nil {
		t.Fatal(err)
	}

	want := e.call("GET", "/api/v1/projects/missing", dave, nil, nil)
	e.wantErr(want, 404, "project_not_found")
	for _, ref := range []string{"fakeforge/bob/notes", "fakeforge/bob/missing"} {
		path := "/api/v1/projects/" + url.PathEscape(ref) + "/tokens"
		for _, method := range []string{"GET", "POST"} {
			got := e.call(method, path, dave, map[string]any{}, nil)
			e.wantErr(got, 404, "project_not_found")
			if *got != *want {
				t.Errorf("%s %s returned %+v, want %+v", method, path, *got, *want)
			}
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
	e.must(e.call("POST", "/api/v1/projects/spa/tokens", alice, map[string]any{"scopes": []string{"preview:deploy", "production:deploy"}}, &prod))
	res = e.mustDeploy(prod.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetProduction}, site{"index.html": "prod"})
	if res.Environment != "production" {
		t.Fatalf("%+v", res)
	}

	// Project tokens can't manage anything.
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
	e.must(e.call("POST", path, bob, map[string]any{"scopes": []string{"preview:deploy", "production:deploy"}}, &tok))
	res := e.mustDeploy(tok.Token, apitypes.DeployRequest{}, site{"index.html": "notes"})
	if res.Project != "notes" {
		t.Fatalf("unexpected project: %s", res.Project)
	}
}
