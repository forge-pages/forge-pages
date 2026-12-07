package server_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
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

func TestUploadBodyLimit(t *testing.T) {
	// The request body may exceed max_upload_size by 2 MiB of multipart overhead, so the archive must
	// stay larger than that after compression.
	e := newEnv(t, "limits:\n  max_upload_size: 1KiB\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	noise := make([]byte, 4<<20)
	_, _ = rand.Read(noise)
	_, err := e.deploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"noise.bin": base64.StdEncoding.EncodeToString(noise)})
	e.wantErr(err, http.StatusRequestEntityTooLarge, "upload_too_large")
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
