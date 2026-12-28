package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// Everything that exists on the forge comes with its URL, and a deployment tells which CI run made it.
func TestForgeLinks(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	web := e.ff.WebURL
	if web == "" {
		web = e.ff.Issuer
	}
	repo := web + "/acme/docs"
	sha := strings.Repeat("ab", 20)

	prod := e.mustDeploy(e.mint("acme/docs", "refs/heads/main"), apitypes.DeployRequest{CommitSHA: sha}, site{"index.html": "v1"})
	preview := e.mustDeploy(e.mint("acme/docs", "refs/pull/7/merge"), apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 7}, site{"index.html": "pr"})

	var p apitypes.Project
	e.must(e.call(http.MethodGet, "/api/v1/projects/docs", alice, nil, &p))
	if want := (apitypes.ProjectLinks{Repository: repo, Namespace: web + "/acme", ProductionBranch: repo + "/tree/refs/heads/main"}); p.Links != want {
		t.Errorf("project links %+v, want %+v", p.Links, want)
	}

	deployment := func(id int64) (d apitypes.Deployment) {
		t.Helper()
		e.must(e.call(http.MethodGet, fmt.Sprintf("/api/v1/projects/docs/deployments/%d", id), alice, nil, &d))
		return d
	}
	d := deployment(prod.DeploymentID)
	if d.CI == nil || d.CI.Actor != "alice" || d.CI.Workflow != "Pages" || d.CI.Event != "push" || d.CI.RunID == "" || d.CI.RunNumber == "" ||
		d.CI.Issuer != e.ff.Issuer || d.CI.Subject != "repo:acme/docs:ref:refs/heads/main" {
		t.Fatalf("CI run %+v", d.CI)
	}
	if want := (apitypes.DeploymentLinks{
		Commit: repo + "/commit/" + sha, Ref: repo + "/tree/refs/heads/main", Run: repo + "/actions/runs/" + d.CI.RunID + "/attempts/1",
		Workflow: repo + "/actions/workflows/pages.yml", Actor: web + "/alice",
	}); d.Links != want {
		t.Errorf("deployment links %+v, want %+v", d.Links, want)
	}
	if d := deployment(preview.DeploymentID); d.Links.PullRequest != repo+"/pull/7" || d.Links.Ref != repo+"/pull/7" {
		t.Errorf("preview deployment links %+v", d.Links)
	}
	var found wire.DeploymentPage
	e.must(e.call(http.MethodGet, "/api/v1/projects/docs/deployments?q=ALICE", alice, nil, &found))
	if found.Total != 2 {
		t.Errorf("search by actor found %d deployments", found.Total)
	}

	// A pending override links to its pull request before anything is deployed.
	e.putAccess(alice, "/api/v1/projects/docs/previews/9/access", apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
	var previews wire.PreviewPage
	e.must(e.call(http.MethodGet, "/api/v1/projects/docs/previews", alice, nil, &previews))
	for _, v := range previews.Items {
		if v.PullRequestURL != fmt.Sprintf("%s/pull/%d", repo, v.Number) {
			t.Errorf("preview %d links to %q", v.Number, v.PullRequestURL)
		}
	}
	if len(previews.Items) != 2 {
		t.Errorf("previews %+v", previews.Items)
	}

	var me apitypes.Me
	e.must(e.call(http.MethodGet, apitypes.MePath, alice, nil, &me))
	var ns wire.NamespacePage
	e.must(e.call(http.MethodGet, apitypes.NamespacesPath, alice, nil, &ns))
	var members wire.NamespaceMemberPage
	e.must(e.call(http.MethodGet, "/api/v1/memberships?namespace=fakeforge%2Facme", alice, nil, &members))
	var repos wire.RepositoryPage
	e.must(e.call(http.MethodGet, "/api/v1/repositories?q=acme/docs", alice, nil, &repos))
	if me.Identities[0].ForgeURL != web+"/alice" || ns.Items[0].ForgeURL != web+"/acme" || members.Items[0].ForgeURL != web+"/alice" || repos.Items[0].ForgeURL != repo || repos.Items[0].NamespaceURL != web+"/acme" {
		t.Errorf("identity %q, namespace %q, member %q, repository %+v", me.Identities[0].ForgeURL, ns.Items[0].ForgeURL, members.Items[0].ForgeURL, repos.Items[0])
	}

	// Project tokens carry no claims, and what the caller says about the commit may be anything.
	var tok apitypes.ProjectToken
	e.must(e.call(http.MethodPost, projectTokensPath("docs"), alice, apitypes.TokenCreateRequest{}, &tok))
	var bound apitypes.ProjectToken
	e.must(e.call(http.MethodPost, projectTokensPath("docs"), alice, apitypes.TokenCreateRequest{Preview: 9}, &bound))
	if tok.PullRequestURL != "" || bound.PullRequestURL != repo+"/pull/9" {
		t.Errorf("token pull requests %q, %q", tok.PullRequestURL, bound.PullRequestURL)
	}
	res := e.mustDeploy(tok.Token, apitypes.DeployRequest{Target: apitypes.DeployTargetPreview, Preview: 8, CommitSHA: "../../evil", Ref: "main"}, site{"index.html": "tok"})
	if d := deployment(res.DeploymentID); d.CI != nil || d.Links != (apitypes.DeploymentLinks{PullRequest: repo + "/pull/8"}) {
		t.Errorf("token deployment: CI %+v, links %+v", d.CI, d.Links)
	}
}

// The other claim layouts record their run too.
func TestForgeRunShapes(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	for _, shape := range []string{"gitlab", "forgejo"} {
		res := e.mustDeploy(e.mint("acme/spa", "refs/heads/main", func(o *fakeforge.MintOptions) { o.Shape = shape }), apitypes.DeployRequest{}, site{"index.html": shape})
		var d apitypes.Deployment
		e.must(e.call(http.MethodGet, fmt.Sprintf("/api/v1/projects/spa/deployments/%d", res.DeploymentID), alice, nil, &d))
		if d.CI == nil || d.CI.RunID == "" || d.CI.Actor != "alice" || d.CI.Workflow == "" || (d.CI.RunNumber == "") != (shape == "gitlab") {
			t.Errorf("%s: %+v", shape, d.CI)
		}
	}
}
