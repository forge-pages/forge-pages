package forge

import (
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

const linkSHA = "9fceb02d0ae598e95dc970b74767f19372d61af8"

func TestLinks(t *testing.T) {
	run := Run{ID: "9001", Number: "12", Attempt: "2", File: ".x/workflows/pages site.yml", SHA: linkSHA}
	for _, tt := range []struct {
		name string
		cfg  config.Forge
		repo string
		// commit, branch, tag, pull, run, workflow and actor
		want [7]string
	}{
		{"github", config.Forge{Host: "github.com", Type: config.ForgeGitHub, URL: "https://github.com"}, "acme/docs", [7]string{
			"https://github.com/acme/docs/commit/" + linkSHA, "https://github.com/acme/docs/tree/refs/heads/feature/log%20in%23", "https://github.com/acme/docs/tree/refs/tags/v1.2",
			"https://github.com/acme/docs/pull/42", "https://github.com/acme/docs/actions/runs/9001/attempts/2",
			"https://github.com/acme/docs/actions/workflows/pages%20site.yml", "https://github.com/alice",
		}},
		{"github.com behind a proxy", config.Forge{Host: "github.com", Type: config.ForgeGitHub, URL: "https://proxy.example/git"}, "acme/docs", [7]string{
			"https://proxy.example/git/acme/docs/commit/" + linkSHA, "https://proxy.example/git/acme/docs/tree/refs/heads/feature/log%20in%23",
			"https://proxy.example/git/acme/docs/tree/refs/tags/v1.2", "https://proxy.example/git/acme/docs/pull/42",
			"https://proxy.example/git/acme/docs/actions/runs/9001/attempts/2", "https://proxy.example/git/acme/docs/actions/workflows/pages%20site.yml",
			"https://proxy.example/git/alice",
		}},
		{"gitlab in nested groups below a path", config.Forge{Host: "code.example", Type: config.ForgeGitLab, URL: "https://code.example/gitlab"}, "acme/web/docs", [7]string{
			"https://code.example/gitlab/acme/web/docs/-/commit/" + linkSHA, "https://code.example/gitlab/acme/web/docs/-/tree/feature/log%20in%23?ref_type=heads",
			"https://code.example/gitlab/acme/web/docs/-/tree/v1.2?ref_type=tags", "https://code.example/gitlab/acme/web/docs/-/merge_requests/42",
			"https://code.example/gitlab/acme/web/docs/-/pipelines/9001", "https://code.example/gitlab/acme/web/docs/-/blob/" + linkSHA + "/.x/workflows/pages%20site.yml",
			"https://code.example/gitlab/alice",
		}},
		{"forgejo over http with a port", config.Forge{Host: "localhost:3000", Type: config.ForgeForgejo, URL: "http://localhost:3000"}, "acme/docs", [7]string{
			"http://localhost:3000/acme/docs/commit/" + linkSHA, "http://localhost:3000/acme/docs/src/branch/feature/log%20in%23",
			"http://localhost:3000/acme/docs/src/tag/v1.2", "http://localhost:3000/acme/docs/pulls/42", "http://localhost:3000/acme/docs/actions/runs/12",
			"http://localhost:3000/acme/docs/actions?workflow=pages+site.yml", "http://localhost:3000/alice",
		}},
		{"gitea", config.Forge{Host: "gitea.example", Type: config.ForgeGitea, URL: "https://gitea.example"}, "acme/docs", [7]string{
			"https://gitea.example/acme/docs/commit/" + linkSHA, "https://gitea.example/acme/docs/src/branch/feature/log%20in%23",
			"https://gitea.example/acme/docs/src/tag/v1.2", "https://gitea.example/acme/docs/pulls/42", "https://gitea.example/acme/docs/actions/runs/9001",
			"https://gitea.example/acme/docs/actions?workflow=pages+site.yml", "https://gitea.example/alice",
		}},
		{"not configured", config.Forge{}, "acme/docs", [7]string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := Registry{}
			if tt.cfg.Host != "" {
				r[tt.cfg.Host] = New(tt.cfg, nil)
			}
			l := r.Links(tt.cfg.Host)
			got := [7]string{
				l.Commit(tt.repo, linkSHA), l.Ref(tt.repo, "refs/heads/feature/log in#"), l.Ref(tt.repo, "refs/tags/v1.2"),
				l.Ref(tt.repo, "refs/pull/42/merge"), l.Run(tt.repo, run), l.Workflow(tt.repo, run), l.User("alice"),
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("%d: got %q, want %q", i, got[i], tt.want[i])
				}
			}
			wantRepo, wantPull := "", tt.want[3]
			if tt.cfg.URL != "" {
				wantRepo = tt.cfg.URL + "/" + tt.repo
			}
			if l.Repo(tt.repo) != wantRepo || l.Owner(tt.repo) != wantRepo || l.Pull(tt.repo, "42") != wantPull {
				t.Errorf("repo %q, owner %q, pull %q", l.Repo(tt.repo), l.Owner(tt.repo), l.Pull(tt.repo, "42"))
			}
		})
	}
}

// Project tokens let the caller choose the commit and ref, so odd values must not make a link.
func TestLinksRefuse(t *testing.T) {
	for _, kind := range []string{config.ForgeGitHub, config.ForgeGitLab, config.ForgeForgejo, config.ForgeGitea} {
		l := New(config.Forge{Host: "forge.example", Type: kind, URL: "https://forge.example"}, nil).Links()
		for _, sha := range []string{"", "abc", "main", "../../evil", linkSHA + "?x", linkSHA + linkSHA} {
			if got := l.Commit("acme/docs", sha); got != "" {
				t.Errorf("%s: commit %q → %s", kind, sha, got)
			}
		}
		for _, ref := range []string{"", "main", "refs/heads/", "refs/heads/../../x", "refs/tags/", "refs/tags/a//b", "refs/pull/x/merge", "refs/pull/0/merge", "refs/pull/42/anything", "refs/pull/42", "refs/notes/x", "refs/heads/" + strings.Repeat("a", 1024)} {
			if got := l.Ref("acme/docs", ref); got != "" {
				t.Errorf("%s: ref %q → %s", kind, ref, got)
			}
		}
		for _, r := range []Run{{}, {ID: "x", Number: "x"}, {ID: "../1", Number: "-1"}} {
			if got := l.Run("acme/docs", r); got != "" {
				t.Errorf("%s: run %+v → %s", kind, r, got)
			}
		}
		for _, file := range []string{"", "../x.yml", "/x.yml"} {
			if got := l.Workflow("acme/docs", Run{File: file, SHA: linkSHA}); got != "" {
				t.Errorf("%s: workflow %q → %s", kind, file, got)
			}
		}
		for _, name := range []string{"", "dependabot[bot]", "a/b", ".."} {
			if got := l.User(name); got != "" {
				t.Errorf("%s: user %q → %s", kind, name, got)
			}
		}
	}
	if got := New(config.Forge{Host: "x", Type: config.ForgeGitLab, URL: "javascript:alert(1)"}, nil).Links().Repo("acme/docs"); got != "" {
		t.Errorf("linked to %s", got)
	}
}
