package server_test

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/cli"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// previewCommentMarker is how the CLI finds its own preview comment to update.
const previewCommentMarker = "<!-- forge-pages:preview -->"

// runCLI runs the forge-pages CLI in-process with the given environment.
func (e *env) runCLI(envVars map[string]string, args ...string) (stdout, stderr string, err error) {
	e.t.Helper()
	var out, errOut bytes.Buffer
	g := &cli.Globals{Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return envVars[k] }}
	root := cli.NewRoot(g)
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&errOut)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

// githubActions returns the environment of a GitHub Actions job on the fake forge. The OIDC token is
// requested from the fake forge's ACTIONS_ID_TOKEN_REQUEST_URL, like on a real runner.
func (e *env) githubActions(repo, ref, event string) map[string]string {
	q := url.Values{"repo": {repo}, "ref": {ref}, "sha": {strings.Repeat("b", 40)}}
	dir := e.t.TempDir()
	return map[string]string{
		"GITHUB_ACTIONS":                 "true",
		"GITHUB_REPOSITORY":              repo,
		"GITHUB_REF":                     ref,
		"GITHUB_SHA":                     strings.Repeat("b", 40),
		"GITHUB_EVENT_NAME":              event,
		"GITHUB_API_URL":                 e.ffURL + "/api/v3",
		"GITHUB_TOKEN":                   "ghs_fake_job_token",
		"GITHUB_OUTPUT":                  filepath.Join(dir, "output"),
		"GITHUB_STEP_SUMMARY":            filepath.Join(dir, "summary"),
		"ACTIONS_ID_TOKEN_REQUEST_URL":   e.ffURL + "/actions/token?" + q.Encode(),
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN": "runtime-token",
		"XDG_CONFIG_HOME":                dir,
	}
}

func TestCLIDeployFromGitHubActions(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")

	siteDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("hello from CI"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(siteDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, ".git", "config"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(t.TempDir(), "forge-pages.yml")
	if err := os.WriteFile(cfgFile, []byte("spa: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Production, on a push to main.
	vars := e.githubActions("acme/docs", main, "push")
	out, errOut, err := e.runCLI(vars, "deploy", siteDir, "--server", e.url, "--config", cfgFile)
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, errOut)
	}
	if strings.TrimSpace(out) != e.siteURL(docs) {
		t.Fatalf("stdout %q", out)
	}
	if code, body := e.body(docs, "/deep/link"); code != 200 || body != "hello from CI" {
		t.Fatalf("site: %d %q", code, body)
	}
	if code, _ := e.body(docs, "/.git/config"); code == 200 {
		if _, body := e.body(docs, "/.git/config"); body == "secret" {
			t.Fatal(".git was uploaded")
		}
	}
	outputs, _ := os.ReadFile(vars["GITHUB_OUTPUT"])
	for _, want := range []string{"url=" + e.siteURL(docs), "project=docs", "environment=production"} {
		if !strings.Contains(string(outputs), want) {
			t.Fatalf("GITHUB_OUTPUT missing %q:\n%s", want, outputs)
		}
	}

	// A preview on a PR, with a sticky comment that is updated in place.
	vars = e.githubActions("acme/docs", pr(9), "pull_request")
	for range 2 {
		if _, errOut, err := e.runCLI(vars, "deploy", siteDir, "--server", e.url, "--config", cfgFile); err != nil {
			t.Fatalf("preview deploy: %v\n%s", err, errOut)
		}
	}
	comments := e.ff.Comments("acme/docs", 9)
	if len(comments) != 1 {
		t.Fatalf("want 1 sticky comment, got %d", len(comments))
	}
	if !strings.Contains(comments[0].Body, previewCommentMarker) || !strings.Contains(comments[0].Body, e.siteURL("pr-9."+docs)) {
		t.Fatalf("comment body:\n%s", comments[0].Body)
	}

	// Closing the PR deletes the preview and updates the comment.
	if _, errOut, err := e.runCLI(vars, "deploy", "--delete", "--server", e.url); err != nil {
		t.Fatalf("delete: %v\n%s", err, errOut)
	}
	if code, _ := e.body("pr-9."+docs, "/"); code != 404 {
		t.Fatalf("preview still serves: %d", code)
	}
	comments = e.ff.Comments("acme/docs", 9)
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "was removed") {
		t.Fatalf("comment after delete: %+v", comments)
	}

	// A fork PR has no OIDC token: the error explains why.
	vars = e.githubActions("acme/docs", pr(10), "pull_request")
	delete(vars, "ACTIONS_ID_TOKEN_REQUEST_URL")
	_, _, err = e.runCLI(vars, "deploy", siteDir, "--server", e.url, "--no-comment")
	if err == nil || !strings.Contains(err.Error(), "id-token: write") {
		t.Fatalf("want a permissions hint, got %v", err)
	}
}

func TestCLICleansUpMergedGitHubPreview(t *testing.T) {
	e := newEnv(t, "")
	admin := e.mustLogin("alice", "")
	e.enable(admin, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", pr(9)), apitypes.DeployRequest{}, site{"index.html": "preview"})

	var token struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/docs/tokens", admin, map[string]string{"description": "preview cleanup"}, &token))
	vars := e.githubActions("acme/docs", main, "pull_request")
	vars["GITHUB_EVENT_PATH"] = filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(vars["GITHUB_EVENT_PATH"], []byte(`{"action":"closed","number":9,"pull_request":{"merged":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	vars["FORGE_PAGES_TOKEN"] = token.Token
	if _, stderr, err := e.runCLI(vars, "deploy", "--delete", "--server", e.url, "--no-comment"); err != nil {
		t.Fatalf("cleanup: %v\n%s", err, stderr)
	}
	if code, _ := e.body("pr-9."+docs, "/"); code != 404 {
		t.Fatalf("preview still serves: %d", code)
	}
}

func TestCLIManagement(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})

	dir := t.TempDir()
	vars := map[string]string{"XDG_CONFIG_HOME": dir}
	if err := os.MkdirAll(filepath.Join(dir, "forge-pages"), 0o700); err != nil {
		t.Fatal(err)
	}
	creds := `{"default":"` + e.url + `","servers":{"` + e.url + `":{"token":"` + alice + `","account":"alice"}}}`
	if err := os.WriteFile(filepath.Join(dir, "forge-pages", "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"whoami"},
		{"project", "list"},
		{"project", "show", "fakeforge/acme/docs"},
		{"deployment", "list", "docs"},
		{"namespace", "list"},
		{"invite", "create"},
		{"token", "create", "fakeforge/acme/docs", "--description", "ci"},
		{"user", "list"},
	} {
		out, errOut, err := e.runCLI(vars, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut)
		}
		if strings.TrimSpace(out) == "" {
			t.Fatalf("%v printed nothing", args)
		}
	}
	out, _, err := e.runCLI(vars, "project", "show", "docs", "--json")
	if err != nil || !strings.Contains(out, `"name": "docs"`) {
		t.Fatalf("project show --json: %v\n%s", err, out)
	}

	// Users show up by name, and admins can rename them.
	out, errOut, err := e.runCLI(vars, "user", "rename", "1", "Alice Admin")
	if err != nil || !strings.Contains(out, `"Alice Admin"`) {
		t.Fatalf("user rename: %v\n%s%s", err, out, errOut)
	}
	out, _, err = e.runCLI(vars, "invite", "list")
	if err != nil || !strings.Contains(out, "CREATED BY") || !strings.Contains(out, "Alice Admin") {
		t.Fatalf("invite list: %v\n%s", err, out)
	}
	if _, _, err := e.runCLI(vars, "user", "rename", "1"); err == nil || !strings.Contains(err.Error(), "missing <name>") {
		t.Fatalf("user rename without a name: %v", err)
	}
}

// loggedInVars writes a credentials file for session and returns the CLI environment using it.
func (e *env) loggedInVars(session string) map[string]string {
	e.t.Helper()
	dir := e.t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "forge-pages"), 0o700); err != nil {
		e.t.Fatal(err)
	}
	creds := `{"default":"` + e.url + `","servers":{"` + e.url + `":{"token":"` + session + `"}}}`
	if err := os.WriteFile(filepath.Join(dir, "forge-pages", "credentials.json"), []byte(creds), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return map[string]string{"XDG_CONFIG_HOME": dir}
}

// runPicking runs the CLI as if on a terminal; pick answers each prompt.
func (e *env) runPicking(vars map[string]string, pick func(prompt string, choices []cli.Choice) string, args ...string) (string, error) {
	e.t.Helper()
	var out bytes.Buffer
	g := &cli.Globals{
		Stdout: &out, Stderr: &out, Getenv: func(k string) string { return vars[k] },
		Choose: func(prompt string, choices []cli.Choice) (string, error) { return pick(prompt, choices), nil },
	}
	root := cli.NewRoot(g)
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&out)
	err := root.Execute()
	return out.String(), err
}

func TestCLIPicksMissingArguments(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	e.mustDeploy(e.mint("acme/docs", pr(4)), apitypes.DeployRequest{}, site{"index.html": "p"})
	vars := e.loggedInVars(alice)

	// Not on a terminal: a clear error instead of a prompt.
	_, _, err := e.runCLI(vars, "project", "show")
	if err == nil || !strings.Contains(err.Error(), "missing <project>") {
		t.Fatalf("want a missing-argument error, got %v", err)
	}

	// On a terminal: choose from the server's data.
	var prompts []string
	pickFirst := func(want string) func(string, []cli.Choice) string {
		return func(prompt string, cs []cli.Choice) string {
			prompts = append(prompts, prompt)
			for _, c := range cs {
				if c.Value == want {
					return c.Value
				}
			}
			t.Fatalf("%s: %q not offered in %+v", prompt, want, cs)
			return ""
		}
	}
	out, err := e.runPicking(vars, pickFirst("spa"), "project", "show")
	if err != nil || !strings.Contains(out, "Name:               spa") {
		t.Fatalf("project show: %v\n%s", err, out)
	}
	// Two arguments in a row: project, then one of its previews.
	answers := map[string]string{"Select a project": "docs", "Select a preview": "4"}
	out, err = e.runPicking(vars, func(p string, _ []cli.Choice) string { prompts = append(prompts, p); return answers[p] }, "preview", "delete")
	if err != nil || !strings.Contains(out, "Deleted preview pr-4 of docs") {
		t.Fatalf("preview delete: %v\n%s", err, out)
	}
	// Nothing to choose from is an error, not an empty prompt.
	_, err = e.runPicking(vars, pickFirst("x"), "preview", "delete", "docs")
	if err == nil || !strings.Contains(err.Error(), "no preview to choose from") {
		t.Fatalf("want nothing_to_select, got %v", err)
	}
	// --json never prompts.
	_, _, err = e.runCLI(vars, "domain", "status", "--json")
	if err == nil || !strings.Contains(err.Error(), "missing <project>") {
		t.Fatalf("--json prompted: %v", err)
	}
	if strings.Join(prompts, ",") != "Select a project,Select a project,Select a preview" {
		t.Fatalf("prompts %q", prompts)
	}
}

func TestCLIDeploymentFiles(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	large := strings.Repeat("0123456789abcdef", 17<<16) // more than an ordinary response may have
	files := site{"index.html": "<h1>home</h1>", "guides/a b.txt": "guide", "guides/bad\x1b[2J.txt": "x", "media/large.bin": large}
	id := strconv.FormatInt(e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, files).DeploymentID, 10)
	vars := e.loggedInVars(alice)
	run := func(args ...string) string {
		t.Helper()
		out, errOut, err := e.runCLI(vars, append([]string{"deployment"}, args...)...)
		if err != nil {
			t.Fatalf("%q: %v\n%s", args, err, errOut)
		}
		return out
	}
	fails := func(code string, args ...string) (message string) {
		t.Helper()
		out, _, err := e.runCLI(vars, append([]string{"deployment"}, args...)...)
		if cliCode(err) != code || out != "" {
			t.Fatalf("%q: %v, want %s\n%s", args, err, code, out)
		}
		return err.Error()
	}

	if out := run("files", "docs", id); out != "PATH        SIZE\nguides/     -\nmedia/      -\nindex.html  13 B\n" {
		t.Fatalf("root:\n%s", out)
	}
	if out := run("files", "docs", id, "guides"); !strings.Contains(out, "guides/a b.txt") || strings.Contains(out, "\x1b") {
		t.Fatalf("folder:\n%q", out)
	}
	if out := run("files", "docs", id, "guides", "--search", "A B", "--json"); !strings.Contains(out, `"path": "guides/a b.txt"`) || strings.Contains(out, "bad") {
		t.Fatalf("JSON:\n%s", out)
	}
	if out := run("files", "docs", id, "--sort", "size", "--order", "desc", "--page-size", "1"); !strings.Contains(out, "index.html") || strings.Contains(out, "guides") {
		t.Fatalf("one page:\n%s", out)
	}
	fails("file_not_found", "files", "docs", id, "nope")
	fails("not_a_directory", "files", "docs", id, "index.html")
	fails("missing_argument", "files", "docs")

	dir := t.TempDir()
	t.Chdir(dir)
	want := func(name, content string) {
		t.Helper()
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != content {
			t.Fatalf("%s holds %d bytes, want %d: %v", name, len(b), len(content), err)
		}
	}
	if out := run("download", "docs", id, "guides/a b.txt"); out != "Saved a b.txt (5 B).\n" {
		t.Fatalf("download: %q", out)
	}
	want("a b.txt", "guide")
	run("download", "docs", id, "media/large.bin")
	want("large.bin", large)

	if msg := fails("file_exists", "download", "docs", id, "index.html", "-o", "a b.txt"); !strings.Contains(msg, "--force") {
		t.Fatalf("no hint: %s", msg)
	}
	want("a b.txt", "guide")
	run("download", "docs", id, "index.html", "-o", "a b.txt", "--force")
	want("a b.txt", files["index.html"])

	if err := os.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if out := run("download", "docs", id, "index.html", "-o", "sub", "--json"); !strings.Contains(out, `"path": "index.html"`) || !strings.Contains(out, `"size": 13`) {
		t.Fatalf("JSON: %s", out)
	}
	want("sub/index.html", files["index.html"])
	if out := run("download", "docs", id, "index.html", "-o", "-"); out != files["index.html"] {
		t.Fatalf("stdout %q", out)
	}
	fails("not_a_file", "download", "docs", id, "guides")
	fails("file_not_found", "download", "docs", id, "nope.txt")
	fails("missing_argument", "download", "docs", id)

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("folder holds %v, %v", entries, err)
	}
}
