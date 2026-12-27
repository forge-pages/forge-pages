package oidc_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
)

const aud = "https://pages.example.com"

func setup(t *testing.T, forgeType string) (*fakeforge.Server, *oidc.Verifier) {
	t.Helper()
	ff, err := fakeforge.New("http://placeholder", fakeforge.DefaultState())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(ff)
	t.Cleanup(ts.Close)
	ff.Issuer = ts.URL
	cfg, err := config.Parse([]byte(`
public_url: ` + aud + `
base_domain: pages.localhost
forges:
  - host: fakeforge
    type: ` + forgeType + `
    url: ` + ts.URL + `
    oidc_issuer: ` + ts.URL + `
`))
	if err != nil {
		t.Fatal(err)
	}
	return ff, oidc.NewVerifier(cfg, http.DefaultClient, time.Now)
}

func TestVerifyShapes(t *testing.T) {
	tests := []struct {
		shape, ref string
		want       oidc.Identity
	}{
		{"github", "refs/heads/main", oidc.Identity{RepoID: "1000", RepoPath: "acme/docs", NamespaceID: "100", NamespacePath: "acme", Ref: "refs/heads/main"}},
		{"github", "refs/pull/7/merge", oidc.Identity{RepoID: "1000", RepoPath: "acme/docs", NamespaceID: "100", NamespacePath: "acme", Ref: "refs/pull/7/merge", PRNumber: 7}},
		{"gitlab", "refs/heads/main", oidc.Identity{RepoID: "1000", RepoPath: "acme/docs", NamespaceID: "100", NamespacePath: "acme", Ref: "refs/heads/main", PipelineSource: "push"}},
		// Forgejo 15 tokens carry paths only; IDs are resolved on the forge by the authenticator.
		{"forgejo", "refs/heads/dev", oidc.Identity{RepoPath: "acme/docs", NamespacePath: "acme", Ref: "refs/heads/dev", ResolveByPath: true}},
		{"forgejo", "refs/pull/3/head", oidc.Identity{RepoPath: "acme/docs", NamespacePath: "acme", Ref: "refs/pull/3/head", PRNumber: 3, ResolveByPath: true}},
	}
	ff, v := setup(t, config.ForgeFake)
	for _, tt := range tests {
		t.Run(tt.shape+" "+tt.ref, func(t *testing.T) {
			tok, err := ff.Mint(fakeforge.MintOptions{Repo: "acme/docs", Ref: tt.ref, Audience: aud, Shape: tt.shape, SHA: "abc"})
			if err != nil {
				t.Fatal(err)
			}
			id, err := v.Verify(context.Background(), tok)
			if err != nil {
				t.Fatal(err)
			}
			if id.Forge != "fakeforge" || id.RepoID != tt.want.RepoID || id.RepoPath != tt.want.RepoPath ||
				id.NamespaceID != tt.want.NamespaceID || id.NamespacePath != tt.want.NamespacePath ||
				id.Ref != tt.want.Ref || id.PRNumber != tt.want.PRNumber || id.SHA != "abc" || id.PipelineSource != tt.want.PipelineSource ||
				id.ResolveByPath != tt.want.ResolveByPath {
				t.Fatalf("got %+v", id)
			}
		})
	}
}

func TestVerifyRejects(t *testing.T) {
	ff, v := setup(t, config.ForgeGitHub)
	now := time.Now()
	base := func() map[string]any {
		return map[string]any{
			"iss": ff.Issuer, "aud": aud, "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
			"sub": "repo:acme/docs:ref:refs/heads/main", "repository": "acme/docs", "repository_id": "1000",
			"repository_owner": "acme", "repository_owner_id": "100", "ref": "refs/heads/main",
		}
	}
	sign := func(c map[string]any) string {
		tok, err := ff.Sign(c)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	mod := func(f func(map[string]any)) string { c := base(); f(c); return sign(c) }

	// sanity: the base token verifies
	if _, err := v.Verify(context.Background(), sign(base())); err != nil {
		t.Fatalf("base token: %v", err)
	}

	hmacTok := func() string {
		h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
		p, _ := json.Marshal(base())
		body := h + "." + base64.RawURLEncoding.EncodeToString(p)
		m := hmac.New(sha256.New, []byte("secret"))
		m.Write([]byte(body))
		return body + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}()
	noneTok := func() string {
		h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
		p, _ := json.Marshal(base())
		return h + "." + base64.RawURLEncoding.EncodeToString(p) + "."
	}()
	other, _ := fakeforge.New(ff.Issuer, fakeforge.DefaultState()) // same issuer, different key
	foreignKey, _ := other.Sign(base())

	cases := map[string]string{
		"unknown issuer":     mod(func(c map[string]any) { c["iss"] = "https://evil.example.com" }),
		"wrong audience":     mod(func(c map[string]any) { c["aud"] = "https://other.example.com" }),
		"multiple audiences": mod(func(c map[string]any) { c["aud"] = []string{aud, "x"} }),
		"expired":            mod(func(c map[string]any) { c["exp"] = now.Add(-2 * time.Minute).Unix() }),
		"too old":            mod(func(c map[string]any) { c["iat"] = now.Add(-15 * time.Minute).Unix() }),
		"future iat":         mod(func(c map[string]any) { c["iat"] = now.Add(5 * time.Minute).Unix() }),
		"future nbf":         mod(func(c map[string]any) { c["nbf"] = now.Add(5 * time.Minute).Unix() }),
		"no iat":             mod(func(c map[string]any) { delete(c, "iat") }),
		"no owner id":        mod(func(c map[string]any) { delete(c, "repository_owner_id") }),
		"hmac":               hmacTok,
		"none":               noneTok,
		"foreign key":        foreignKey,
		"garbage":            "a.b.c",
	}
	for name, tok := range cases {
		t.Run(name, func(t *testing.T) {
			if id, err := v.Verify(context.Background(), tok); err == nil {
				t.Fatalf("expected rejection, got %+v", id)
			}
		})
	}
	// within clock skew is fine
	if _, err := v.Verify(context.Background(), mod(func(c map[string]any) { c["exp"] = now.Add(-30 * time.Second).Unix() })); err != nil {
		t.Fatalf("exp within skew: %v", err)
	}
}

func TestNormalizeFixtures(t *testing.T) {
	// Claim sets modelled on the forges' documentation. Replace with captured real tokens (M1).
	gh := map[string]any{
		"repository": "octo-org/octo-repo", "repository_id": "74", "repository_owner": "octo-org",
		"repository_owner_id": "65", "ref": "refs/pull/12/merge", "sha": "e0f", "event_name": "pull_request",
	}
	gl := map[string]any{
		"project_id": "22", "project_path": "mygroup/sub/myproject", "namespace_id": "4",
		"namespace_path": "mygroup/sub", "ref": "feature", "ref_type": "branch", "pipeline_source": "merge_request_event",
	}
	// A real Forgejo 15.0 token's claims (values from the local dev instance).
	fj := map[string]any{
		"actor": "alice", "base_ref": "", "event_name": "push", "head_ref": "", "ref": "refs/heads/main",
		"ref_protected": "false", "ref_type": "branch", "repository": "acme/docs", "repository_owner": "acme",
		"run_attempt": "1", "run_id": "8", "run_number": "8", "sha": "ca86ce3aa55f77640fad5ed628343b1374f30eed",
		"sub": "repo:acme/docs:ref:refs/heads/main", "workflow": "claims.yml",
		"workflow_ref": "acme/docs/.forgejo/workflows/claims.yml@refs/heads/main",
	}
	id, err := oidc.Normalize(config.ForgeGitHub, gh)
	if err != nil || id.PRNumber != 12 || id.NamespaceID != "65" || !id.PullRequest || id.PRNumberFromRequest {
		t.Fatalf("github: %+v %v", id, err)
	}
	id, err = oidc.Normalize(config.ForgeGitLab, gl)
	if err != nil || id.Ref != "refs/heads/feature" || id.PRNumber != 0 || id.NamespacePath != "mygroup/sub" ||
		!id.PullRequest || !id.PRNumberFromRequest || !id.MergeRequestPipeline {
		t.Fatalf("gitlab: %+v %v", id, err)
	}
	gl["ref"] = "refs/heads/feature"
	gl["ref_type"] = "tag"
	gl["ref_path"] = "refs/tags/refs/heads/feature"
	id, err = oidc.Normalize(config.ForgeGitLab, gl)
	if err != nil || id.Ref != "refs/tags/refs/heads/feature" {
		t.Fatalf("gitlab tag normalization: %+v %v", id, err)
	}
	gl["ref_path"] = "refs/heads/feature"
	if _, err := oidc.Normalize(config.ForgeGitLab, gl); err == nil {
		t.Fatal("accepted inconsistent GitLab ref claims")
	}
	id, err = oidc.Normalize(config.ForgeForgejo, fj)
	if err != nil || !id.ResolveByPath || id.RepoID != "" || id.NamespaceID != "" || id.RepoPath != "acme/docs" || id.NamespacePath != "acme" {
		t.Fatalf("forgejo: %+v %v", id, err)
	}
	// IDs are never derived from names, even when a sub looks like it contains some.
	fj["sub"] = "repo:acme-100/docs-1000:ref:refs/heads/main"
	if id, _ := oidc.Normalize(config.ForgeForgejo, fj); id.NamespaceID != "" || id.RepoID != "" {
		t.Fatalf("forgejo IDs from sub: %+v", id)
	}
	// Tokens that do carry ID claims use them.
	fj["repository_id"], fj["repository_owner_id"] = "34", "12"
	if id, _ := oidc.Normalize(config.ForgeForgejo, fj); id.ResolveByPath || id.RepoID != "34" || id.NamespaceID != "12" {
		t.Fatalf("forgejo with ID claims: %+v", id)
	}
}

// What the claims tell about the CI run. Missing claims, or a workflow from another repository, never
// fail a deploy.
func TestNormalizeRun(t *testing.T) {
	gitHub := map[string]any{
		"repository": "Acme/docs", "repository_id": "1", "repository_owner": "Acme", "repository_owner_id": "2",
		"ref": "refs/heads/main", "event_name": "push",
	}
	gitLab := map[string]any{
		"project_id": "1", "project_path": "acme/web/docs", "namespace_id": "2", "namespace_path": "acme/web",
		"ref": "main", "ref_type": "branch", "pipeline_source": "push",
	}
	for _, tt := range []struct {
		name, forgeType string
		base, claims    map[string]any
		want            oidc.Run
	}{
		{"github", config.ForgeGitHub, gitHub, map[string]any{
			"run_id": "9876543210", "run_number": "128", "run_attempt": "2", "actor": "alice", "workflow": "Pages",
			"workflow_ref": "acme/docs/.github/workflows/pages.yml@refs/heads/main", "workflow_sha": "abc1234",
		}, oidc.Run{
			Event: "push", ID: "9876543210", Number: "128", Attempt: "2", Workflow: "Pages",
			WorkflowFile: ".github/workflows/pages.yml", WorkflowSHA: "abc1234", Actor: "alice",
		}},
		{"workflow without its name", config.ForgeGitHub, gitHub, map[string]any{
			"workflow_ref": "acme/docs/.github/workflows/pages.yml@refs/heads/main",
		}, oidc.Run{Event: "push", Workflow: ".github/workflows/pages.yml", WorkflowFile: ".github/workflows/pages.yml"}},
		{"github without run claims", config.ForgeGitHub, gitHub, nil, oidc.Run{Event: "push"}},
		{"workflow from another repository", config.ForgeForgejo, gitHub, map[string]any{
			"run_id": "8", "run_number": "3", "workflow_ref": "acme/docs-ci/.forgejo/workflows/pages.yml@refs/heads/main",
		}, oidc.Run{Event: "push", ID: "8", Number: "3"}},
		{"gitlab", config.ForgeGitLab, gitLab, map[string]any{
			"pipeline_id": "574", "user_login": "bob", "ci_config_sha": "def5678",
			"ci_config_ref_uri": "gitlab.example.com/acme/web/docs//ci/pages.yml@refs/heads/main",
		}, oidc.Run{Event: "push", ID: "574", Workflow: "ci/pages.yml", WorkflowFile: "ci/pages.yml", WorkflowSHA: "def5678", Actor: "bob"}},
		{"gitlab with an external configuration", config.ForgeGitLab, gitLab, map[string]any{
			"pipeline_id": float64(574), "ci_config_ref_uri": nil, "ci_config_sha": nil,
		}, oidc.Run{Event: "push", ID: "574"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := maps.Clone(tt.base)
			maps.Copy(c, tt.claims)
			id, err := oidc.Normalize(tt.forgeType, c)
			if err != nil || id.Run != tt.want {
				t.Fatalf("got %+v, %v", id, err)
			}
		})
	}
}

func TestNormalizePullRequestFacts(t *testing.T) {
	for _, tt := range []struct {
		name, forgeType string
		claims          map[string]any
		pr, fromRequest bool
		mrPipeline      bool
		number          int
	}{
		{"github push", config.ForgeGitHub, map[string]any{"ref": "refs/heads/main", "event_name": "push"}, false, false, false, 0},
		{"github pr", config.ForgeGitHub, map[string]any{"ref": "refs/pull/3/merge", "event_name": "pull_request"}, true, false, false, 3},
		{"github pr without number", config.ForgeGitHub, map[string]any{"ref": "refs/heads/feature", "event_name": "pull_request_target"}, true, false, false, 0},
		{"gitlab push", config.ForgeGitLab, map[string]any{"pipeline_source": "push"}, false, true, false, 0},
		{"gitlab mr", config.ForgeGitLab, map[string]any{"pipeline_source": "merge_request_event"}, true, true, true, 0},
		{"gitlab external pr", config.ForgeGitLab, map[string]any{"pipeline_source": "external_pull_request_event"}, true, true, false, 0},
		{"fake gitlab-shaped mr", config.ForgeFake, map[string]any{"fakeforge_shape": "gitlab", "project_id": "1", "pipeline_source": "merge_request_event"}, true, true, true, 0},
		{"fake github-shaped pr", config.ForgeFake, map[string]any{"fakeforge_shape": "github", "repository_owner_id": "1", "ref": "refs/pull/5/head"}, true, false, false, 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := map[string]any{
				"repository": "acme/docs", "repository_id": "1", "repository_owner": "acme", "repository_owner_id": "1",
				"project_id": "1", "project_path": "acme/docs", "namespace_id": "1", "namespace_path": "acme",
				"ref": "main", "ref_type": "branch",
			}
			if tt.forgeType == config.ForgeFake && !has(tt.claims, "project_id") {
				delete(c, "project_id")
			}
			for k, v := range tt.claims {
				c[k] = v
			}
			id, err := oidc.Normalize(tt.forgeType, c)
			if err != nil {
				t.Fatal(err)
			}
			if id.PullRequest != tt.pr || id.PRNumberFromRequest != tt.fromRequest || id.MergeRequestPipeline != tt.mrPipeline || id.PRNumber != tt.number {
				t.Fatalf("got %+v", id)
			}
		})
	}
}

func has(m map[string]any, k string) bool { _, ok := m[k]; return ok }

func TestMatchesGitLabNamespace(t *testing.T) {
	for _, c := range []struct {
		tok, enabled string
		want         bool
	}{
		{"acme", "acme", true},
		{"acme/web", "acme", true},
		{"Acme/Web", "acme", true},
		{"acme-evil", "acme", false},
		{"acm", "acme", false},
		{"acme", "acme/web", false},
	} {
		if got := oidc.MatchesGitLabNamespace(c.tok, c.enabled); got != c.want {
			t.Errorf("%q vs %q: got %v", c.tok, c.enabled, got)
		}
	}
	_ = strings.ToLower
}
