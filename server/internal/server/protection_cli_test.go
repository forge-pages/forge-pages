package server_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/cli"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// runCLIStdin runs the CLI in-process with standard input.
func (e *env) runCLIStdin(vars map[string]string, stdin string, args ...string) (stdout, stderr string, err error) {
	e.t.Helper()
	var out, errOut bytes.Buffer
	g := &cli.Globals{Stdout: &out, Stderr: &errOut, Stdin: strings.NewReader(stdin), Getenv: func(k string) string { return vars[k] }}
	root := cli.NewRoot(g)
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&errOut)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func cliCode(err error) string {
	var e *apierr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// bearer fetches a site page with a project token, as an automated test job would.
func (e *env) bearer(host, path, token string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, e.url+path, nil)
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// writeSite writes a one-page site for CLI deploys.
func writeSite(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The protection commands of the CLI against the real server: registering a protected project before
// its first deploy, access changes, pending preview overrides, CI outputs, and scoped project tokens.
func TestCLIProtection(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	vars := e.loggedInVars(alice)
	const repo = "fakeforge/acme/docs"

	// Registered before the first deploy, production password protected from the first byte. The
	// password comes from standard input, never from an argument.
	out, errOut, err := e.runCLIStdin(vars, "correct horse battery\n", "project", "create", repo,
		"--production-access", "password", "--password-stdin", "--production-branch", "main")
	if err != nil {
		t.Fatalf("project create: %v\n%s", err, errOut)
	}
	if !strings.Contains(out, "Registered docs (fakeforge/acme/docs).") ||
		!strings.Contains(out, "Production access:  password, set here") || strings.Contains(out, "correct horse") {
		t.Fatalf("project create output:\n%s", out)
	}
	if _, _, err := e.runCLI(vars, "project", "create", repo); cliCode(err) != "project_exists" {
		t.Fatalf("second create: %v", err)
	}
	if _, _, err := e.runCLI(vars, "project", "create", "fakeforge/acme/nope"); cliCode(err) != "project_not_found" {
		t.Fatalf("unknown repo: %v", err)
	}
	if _, _, err := e.runCLIStdin(vars, "short\n", "project", "set", "docs", "--preview-access", "password", "--password-stdin"); cliCode(err) != "password_too_short" {
		t.Fatalf("short password: %v", err)
	}

	// A preview override before the PR exists is pending; a generated preview default is shown once
	// and is the only thing --quiet prints.
	out, _, err = e.runCLI(vars, "preview", "set", "docs", "7", "--access", "private")
	if err != nil || !strings.Contains(out, "pending until the first deploy") {
		t.Fatalf("preview set: %v\n%s", err, out)
	}
	previewPassword, _, err := e.runCLI(vars, "-q", "project", "set", "docs", "--preview-access", "password", "--generate-password")
	previewPassword = strings.TrimSpace(previewPassword)
	if err != nil || !threeWords.MatchString(previewPassword) {
		t.Fatalf("generated preview password: %v %q", err, previewPassword)
	}
	out, _, err = e.runCLI(vars, "project", "access", "docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"password", "pr-7", "private", "pending"} {
		if !strings.Contains(out, want) {
			t.Fatalf("project access lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, previewPassword) || strings.Contains(out, "correct horse") {
		t.Fatalf("project access shows a password:\n%s", out)
	}

	// CI deploys report the effective access: production password, PR 7 its pending private override,
	// PR 8 the password preview default.
	for _, tc := range []struct {
		ref, event, body, access string
	}{
		{main, "push", "home", "password"},
		{pr(7), "pull_request", "pr7", "private"},
		{pr(8), "pull_request", "pr8", "password"},
	} {
		ci := e.githubActions("acme/docs", tc.ref, tc.event)
		_, errOut, err := e.runCLI(ci, "deploy", writeSite(t, tc.body), "--server", e.url)
		if err != nil {
			t.Fatalf("deploy %s: %v\n%s", tc.ref, err, errOut)
		}
		outputs, _ := os.ReadFile(ci["GITHUB_OUTPUT"])
		if !strings.Contains(string(outputs), "access="+tc.access+"\n") {
			t.Fatalf("deploy %s outputs:\n%s", tc.ref, outputs)
		}
		if !strings.Contains(errOut, "Access: ") {
			t.Fatalf("deploy %s stderr lacks the access line:\n%s", tc.ref, errOut)
		}
	}
	out, _, _ = e.runCLI(vars, "preview", "list", "docs")
	if !strings.Contains(out, "ACCESS") || !strings.Contains(out, "pr-7     private ") || !strings.Contains(out, "password (project)") {
		t.Fatalf("preview list:\n%s", out)
	}
	if code, _ := e.body(docs, "/"); code != http.StatusUnauthorized {
		t.Fatalf("anonymous production: %d", code)
	}
	if p := e.browser().passwordSignIn(docs, "/", "correct horse battery"); p.status != 200 || p.body != "home" {
		t.Fatalf("password sign-in: %d %q", p.status, p.body)
	}
	if p := e.browser().passwordSignIn("pr-8."+docs, "/", previewPassword); p.status != 200 || p.body != "pr8" {
		t.Fatalf("preview password sign-in: %d %q", p.status, p.body)
	}

	// Project tokens: explicit scopes, a PR binding, and the default preview:deploy.
	token := func(args ...string) string {
		t.Helper()
		out, errOut, err := e.runCLI(vars, append([]string{"-q", "token", "create", repo}, args...)...)
		if err != nil {
			t.Fatalf("token create %v: %v\n%s", args, err, errOut)
		}
		return strings.TrimSpace(out)
	}
	prodRead := token("--scope", "production:read", "--description", "smoke tests")
	pr7Read := token("--scope", "preview:read", "--preview", "7")
	deployOnly := token()
	for _, tc := range []struct {
		host, token string
		status      int
		body        string
	}{
		{docs, prodRead, 200, "home"},
		{"pr-7." + docs, prodRead, 403, ""},
		{"pr-7." + docs, pr7Read, 200, "pr7"},
		{"pr-8." + docs, pr7Read, 403, ""},
		{docs, pr7Read, 403, ""},
		{docs, deployOnly, 403, ""},
		{docs, "fp_invalid", 401, ""},
	} {
		code, body := e.bearer(tc.host, "/", tc.token)
		if code != tc.status || (tc.body != "" && body != tc.body) {
			t.Errorf("GET %s with a token: %d %q, want %d %q", tc.host, code, body, tc.status, tc.body)
		}
	}
	out, _, err = e.runCLI(vars, "token", "list", "docs")
	if err != nil || !strings.Contains(out, "production:read") || !strings.Contains(out, "preview:read (pr-7)") ||
		!strings.Contains(out, "preview:deploy") || !strings.Contains(out, "smoke tests") {
		t.Fatalf("token list: %v\n%s", err, out)
	}

	// Read tokens can't deploy, and a PR-bound token only touches its own preview.
	ci := e.githubActions("acme/docs", pr(9), "pull_request")
	ci["FORGE_PAGES_TOKEN"] = pr7Read
	if _, _, err := e.runCLI(ci, "deploy", writeSite(t, "x"), "--server", e.url); cliCode(err) != "scope_missing" && cliCode(err) != "preview_mismatch" {
		t.Fatalf("deploy with a read token: %v", err)
	}
	ci = e.githubActions("acme/docs", pr(9), "pull_request")
	ci["FORGE_PAGES_TOKEN"] = deployOnly
	if _, errOut, err := e.runCLI(ci, "deploy", writeSite(t, "pr9"), "--server", e.url); err != nil {
		t.Fatalf("deploy with the default token: %v\n%s", err, errOut)
	}

	// Explicitly empty or zero values are rejected before any request.
	for _, args := range [][]string{
		{"--preview", "0"},
		{"--scope", ""},
		{"--allow-production=false"},
		{"--expires="},
	} {
		if _, _, err := e.runCLI(vars, append([]string{"token", "create", repo}, args...)...); err == nil {
			t.Errorf("token create %v succeeded", args)
		}
	}
	out, _, _ = e.runCLI(vars, "token", "list", "docs")
	if n := strings.Count(out, "\n"); n != 4 { // header + three tokens
		t.Fatalf("rejected token creations left tokens behind:\n%s", out)
	}

	// Back to public: the change is reported with its source and anyone can read again.
	out, _, err = e.runCLI(vars, "project", "set", "docs", "--production-access", "public")
	if err != nil || !strings.Contains(out, "public, set here") {
		t.Fatalf("project set public: %v\n%s", err, out)
	}
	if code, body := e.body(docs, "/"); code != 200 || body != "home" {
		t.Fatalf("public production: %d %q", code, body)
	}
	out, _, err = e.runCLI(vars, "preview", "set", "docs", "7", "--access", "inherit")
	if err != nil || !strings.Contains(out, "password, inherited from the project") {
		t.Fatalf("preview set inherit: %v\n%s", err, out)
	}
}
