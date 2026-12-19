package cienv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func vars(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDetect(t *testing.T) {
	event := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(event, []byte(`{"number": 12, "pull_request": {"number": 12, "head": {"sha": "headsha"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		env           map[string]string
		ci, repo, sha string
		pr            int
	}{
		"github push": {
			env: map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_REPOSITORY": "acme/docs", "GITHUB_SHA": "s", "GITHUB_REF": "refs/heads/main", "GITHUB_EVENT_NAME": "push"},
			ci:  GitHub, repo: "acme/docs", sha: "s",
		},
		"github pr": {
			env: map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_SHA": "merge", "GITHUB_REF": "refs/pull/12/merge", "GITHUB_EVENT_NAME": "pull_request", "GITHUB_EVENT_PATH": event},
			ci:  GitHub, sha: "headsha", pr: 12,
		},
		"forgejo (also sets GITHUB_ACTIONS)": {
			env: map[string]string{"GITHUB_ACTIONS": "true", "FORGEJO_ACTIONS": "true", "GITHUB_REF": "refs/pull/3/head", "GITHUB_EVENT_NAME": "pull_request"},
			ci:  Forgejo, pr: 3,
		},
		"gitlab mr": {
			env: map[string]string{"GITLAB_CI": "true", "CI_PROJECT_PATH": "acme/docs", "CI_COMMIT_SHA": "s", "CI_PIPELINE_SOURCE": "merge_request_event", "CI_MERGE_REQUEST_IID": "7"},
			ci:  GitLab, repo: "acme/docs", sha: "s", pr: 7,
		},
		"gitlab push": {
			env: map[string]string{"GITLAB_CI": "true", "CI_PIPELINE_SOURCE": "push", "CI_MERGE_REQUEST_IID": "7"},
			ci:  GitLab,
		},
		"woodpecker pr": {
			env: map[string]string{"CI": "woodpecker", "CI_REPO": "acme/docs", "CI_PIPELINE_EVENT": "pull_request", "CI_COMMIT_PULL_REQUEST": "4"},
			ci:  Woodpecker, repo: "acme/docs", pr: 4,
		},
		"generic": {env: map[string]string{"CI": "true"}, ci: Generic},
		"local":   {env: map[string]string{}, ci: None},
	} {
		t.Run(name, func(t *testing.T) {
			e := Detect(vars(tc.env))
			if e.Name != tc.ci || e.PRNumber != tc.pr || (tc.repo != "" && e.Repo != tc.repo) || (tc.sha != "" && e.SHA != tc.sha) {
				t.Fatalf("got %+v", e)
			}
		})
	}
}

func TestIDToken(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rt" || r.URL.Query().Get("audience") != "https://pages.example.com" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"value":"jwt"}`))
	}))
	defer ts.Close()
	e := Detect(vars(map[string]string{"GITHUB_ACTIONS": "true", "ACTIONS_ID_TOKEN_REQUEST_URL": ts.URL + "/?api-version=2.0", "ACTIONS_ID_TOKEN_REQUEST_TOKEN": "rt"}))
	if tok, err := e.IDToken(context.Background(), "https://pages.example.com"); err != nil || tok != "jwt" {
		t.Fatalf("IDToken = %q, %v", tok, err)
	}
	e = Detect(vars(map[string]string{"GITLAB_CI": "true", "FORGE_PAGES_ID_TOKEN": "gl-jwt"}))
	if tok, err := e.IDToken(context.Background(), "x"); err != nil || tok != "gl-jwt" {
		t.Fatalf("GitLab IDToken = %q, %v", tok, err)
	}
	e = Detect(vars(map[string]string{"GITLAB_CI": "true"}))
	if _, err := e.IDToken(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "id_tokens") {
		t.Fatalf("want a GitLab hint, got %v", err)
	}
}

func TestWriteOutputs(t *testing.T) {
	dir := t.TempDir()
	out, sum := filepath.Join(dir, "out"), filepath.Join(dir, "sum")
	e := Detect(vars(map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_OUTPUT": out, "GITHUB_STEP_SUMMARY": sum}))
	if err := e.WriteOutputs(Outputs{URL: "https://docs.p.org", Project: "docs", Environment: "production", Access: "private", Warnings: []string{"dns"}}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	if string(raw) != "url=https://docs.p.org\nproject=docs\nenvironment=production\naccess=private\n" {
		t.Fatalf("GITHUB_OUTPUT: %q", raw)
	}
	raw, _ = os.ReadFile(sum)
	if !strings.Contains(string(raw), "https://docs.p.org") || !strings.Contains(string(raw), "dns") || !strings.Contains(string(raw), "| Access | 🔒 private") {
		t.Fatalf("summary: %q", raw)
	}

	// GitLab: a dotenv report for later jobs.
	t.Chdir(dir)
	gl := Detect(vars(map[string]string{"GITLAB_CI": "true"}))
	if err := gl.WriteOutputs(Outputs{URL: "https://pr-1.docs.p.org", Project: "docs", Environment: "pr-1", Access: "password"}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, dotenvFile))
	if !strings.Contains(string(raw), "FORGE_PAGES_ACCESS=password\n") {
		t.Fatalf("dotenv: %q", raw)
	}
}

func TestAccessLabelNeverHoldsSecrets(t *testing.T) {
	for _, mode := range []string{"public", "private", "password", ""} {
		if l := AccessLabel(mode); strings.Contains(l, "fp_") || strings.Contains(l, "?") || strings.Contains(l, "://") {
			t.Errorf("%s: %q", mode, l)
		}
	}
}
