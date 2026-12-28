package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func onePage(items ...map[string]any) map[string]any {
	return map[string]any{"page": 1, "page_size": 100, "total": len(items), "items": items}
}

func TestNamespaceManagement(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"GET /api/v1/memberships": onePage(
			map[string]any{"identity": "fakeforge/alice", "account_id": 1, "account_name": "alice", "status": "owner", "joined_at": "2026-01-02T03:04:05Z"},
			map[string]any{"identity": "fakeforge/dave", "account_id": 4, "account_name": "dave", "status": "not_owner", "joined_at": "2026-01-02T03:04:05Z"},
		),
		"GET /api/v1/namespace-impact":               onePage(map[string]any{"kind": "project", "name": "docs", "action": "disable_deployments_or_delete"}),
		"POST /api/v1/namespaces":                    map[string]any{"namespace": "fakeforge/acme", "kind": "org", "result": "joined"},
		"DELETE /api/v1/namespaces/fakeforge%2Facme": map[string]any{"disabled": "fakeforge/acme", "deleted_projects": 1},
		"GET /api/v1/namespaces/fakeforge%2Facme": map[string]any{
			"namespace": "fakeforge/acme", "forge": "fakeforge", "path": "acme", "id": "100", "kind": "org", "member_count": 2,
			"enabled_by": 1, "enabled_by_name": "alice", "enabled_at": "2026-01-02T03:04:05Z", "capabilities": map[string]any{"delete": true},
		},
	})
	out, _, err := f.run(runOpts{}, "namespace", "show", "fakeforge/acme")
	if err != nil || !strings.Contains(out, "2 members") || !strings.Contains(out, "alice") || !strings.Contains(out, "git pages namespace disable fakeforge/acme") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	out, _, err = f.run(runOpts{}, "namespace", "member", "list", "fakeforge/acme")
	if err != nil || !strings.Contains(out, "fakeforge/dave") || !strings.Contains(out, "⚠ no longer owner") || !strings.Contains(out, "owner") {
		t.Fatalf("member list: %v\n%s", err, out)
	}
	out, _, err = f.run(runOpts{}, "namespace", "impact", "fakeforge/acme")
	if err != nil || !strings.Contains(out, "project") || !strings.Contains(out, "docs") {
		t.Fatalf("impact: %v\n%s", err, out)
	}
	if _, _, err = f.run(runOpts{}, "namespace", "enable", "fakeforge/acme", "--identity", "fakeforge/alice-work"); err != nil {
		t.Fatal(err)
	}
	if b := f.body("POST /api/v1/namespaces"); b["namespace"] != "fakeforge/acme" || b["identity"] != "fakeforge/alice-work" {
		t.Fatalf("enable body %+v", b)
	}

	// Cascading deletion names the projects before asking.
	_, stderr, err := f.run(runOpts{stdin: "n\n"}, "namespace", "disable", "fakeforge/acme", "--delete-projects")
	if err == nil || !strings.Contains(stderr, "delete its 1 project(s) (docs)?") {
		t.Fatalf("declined deletion: %v\n%s", err, stderr)
	}
	if _, called := f.bodies["DELETE /api/v1/namespaces/fakeforge%2Facme"]; called {
		t.Fatal("deleted after declining")
	}
	out, _, err = f.run(runOpts{stdin: "y\n"}, "namespace", "disable", "fakeforge/acme", "--delete-projects")
	if err != nil || !strings.Contains(out, "Deleted 1 project(s).") {
		t.Fatalf("deletion: %v\n%s", err, out)
	}
}

func TestDeploymentShowAndAccountRemoval(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"GET /api/v1/projects/docs/deployments/7": map[string]any{
			"id": 7, "environment": "production", "status": "active", "commit_sha": "abc123", "files": 3, "bytes": 2048, "created_by": "ci", "created_at": "2026-01-02T03:04:05Z",
		},
		"GET /api/v1/users": onePage(map[string]any{"id": 2, "name": "bob", "role": "member", "identities": []any{}, "personal_namespaces": []any{}}),
		"GET /api/v1/users/2/impact": onePage(
			map[string]any{"kind": "token", "name": "fakeforge/acme/docs #3", "action": "revoke"},
			map[string]any{"kind": "namespace", "name": "fakeforge/bob", "action": "disable"},
		),
		"DELETE /api/v1/users/2": nil,
	})
	out, _, err := f.run(runOpts{}, "deployment", "show", "docs", "7")
	if err != nil || !strings.Contains(out, "Environment:  production") || !strings.Contains(out, "Files:        3 (2.0 KiB)") {
		t.Fatalf("deployment show: %v\n%s", err, out)
	}
	if strings.Contains(out, "CI") || strings.Contains(out, "http") {
		t.Fatalf("shows CI details of a deployment without any:\n%s", out)
	}
	if _, _, err := f.run(runOpts{}, "deployment", "show", "docs", "x"); err == nil {
		t.Fatal("accepted an invalid deployment id")
	}
	_, stderr, err := f.run(runOpts{stdin: "y\n"}, "user", "remove", "2")
	if err != nil || !strings.Contains(stderr, "Remove bob? Revokes 1 project token(s) they created. Disables personal namespace(s) fakeforge/bob.") {
		t.Fatalf("remove: %v\n%s", err, stderr)
	}
}

func TestShowLinks(t *testing.T) {
	const repo = "https://fakeforge/acme/docs"
	f := newFakeAPI(t, map[string]any{
		"GET /api/v1/projects/docs": map[string]any{
			"name": "docs", "forge": "fakeforge", "repo": "acme/docs", "namespace": "fakeforge/acme", "namespace_enabled": true, "production_branch": "main",
			"links": map[string]any{"repository": repo, "namespace": "https://fakeforge/acme"},
		},
		"GET /api/v1/projects/docs/deployments/8": map[string]any{
			"id": 8, "environment": "pr-42", "status": "active", "commit_sha": "abc1234", "ref": "refs/pull/42/merge", "created_by": "oidc:repo:acme/docs:pull_request",
			"created_at": "2026-01-02T03:04:05Z",
			"ci":         map[string]any{"issuer": "https://token.fakeforge", "subject": "repo:acme/docs:pull_request", "event": "pull_request", "run_id": "555", "workflow": "Pages", "actor": "alice"},
			"links":      map[string]any{"commit": repo + "/commit/abc1234", "pull_request": repo + "/pull/42", "ref": repo + "/pull/42", "run": repo + "/runs/555", "actor": "https://fakeforge/alice"},
		},
	})
	out, _, err := f.run(runOpts{}, "project", "show", "docs")
	if want := "Repository:         fakeforge/acme/docs  " + repo + "\nNamespace:          fakeforge/acme  https://fakeforge/acme\n"; err != nil || !strings.Contains(out, want) || !strings.Contains(out, "Production branch:  main\n") {
		t.Fatalf("project show: %v\n%s", err, out)
	}
	out, _, err = f.run(runOpts{}, "deployment", "show", "docs", "8")
	want := `Deployment:   8
Environment:  pr-42
Status:       active
Pull request: PR 42  ` + repo + `/pull/42
Commit:       abc1234  ` + repo + `/commit/abc1234
Ref:          PR 42  ` + repo + `/pull/42
CI run:       #555  ` + repo + `/runs/555
Workflow:     Pages
Triggered by: alice  https://fakeforge/alice
CI issuer:    https://token.fakeforge
CI subject:   repo:acme/docs:pull_request
CI event:     pull_request
Files:        0 (0 B)
Created:      `
	if err != nil || !strings.HasPrefix(out, want) {
		t.Fatalf("deployment show: %v\n%s", err, out)
	}
}

// Commands without a response body still say what they did, and with --json print an object.
func TestRevokingSessions(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"DELETE /api/v1/me/sessions/abc":  nil,
		"DELETE /api/v1/me/sessions":      nil,
		"DELETE /api/v1/users/2/sessions": nil,
	})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"session", "revoke", "abc"}, "Revoked session abc."},
		{[]string{"session", "revoke-others", "--yes"}, "Revoked every session except this one."},
		{[]string{"user", "revoke-sessions", "2", "--yes"}, "Revoked every session of account 2."},
	} {
		out, _, err := f.run(runOpts{}, tc.args...)
		if err != nil || strings.TrimSpace(out) != tc.want {
			t.Errorf("%v: %v\n%s", tc.args, err, out)
		}
		out, _, err = f.run(runOpts{}, append(tc.args, "--json")...)
		if err != nil || strings.TrimSpace(out) != "{}" {
			t.Errorf("%v --json: %v\n%s", tc.args, err, out)
		}
	}
}

func TestMissingArguments(t *testing.T) {
	f := newFakeAPI(t, nil)
	for _, args := range [][]string{
		{"session", "revoke"},
		{"user", "revoke-sessions"},
		{"deployment", "show"},
		{"deployment", "show", "docs"},
	} {
		if _, _, err := f.run(runOpts{}, args...); errCode(err) != "missing_argument" {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// --json keeps the shape it had before lists were paged.
func TestTLSStatusJSON(t *testing.T) {
	f := newFakeAPI(t, map[string]any{"GET /api/v1/tls": onePage(map[string]any{"hostname": "docs.pages.test", "state": "ready"})})
	out, _, err := f.run(runOpts{}, "tls", "status", "--json")
	var inv struct {
		Certificates []struct{ Hostname string }
	}
	if err != nil || json.Unmarshal([]byte(out), &inv) != nil || len(inv.Certificates) != 1 || inv.Certificates[0].Hostname != "docs.pages.test" {
		t.Fatalf("%v\n%s", err, out)
	}
}
