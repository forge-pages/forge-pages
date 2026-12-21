package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/forge-pages/forge-pages/cli/internal/credentials"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// fakeAPI answers "METHOD /path" with canned JSON and records request bodies.
type fakeAPI struct {
	t         *testing.T
	srv       *httptest.Server
	mu        sync.Mutex
	responses map[string]any
	bodies    map[string]map[string]any
	auth      []string
}

func newFakeAPI(t *testing.T, responses map[string]any) *fakeAPI {
	f := &fakeAPI{t: t, responses: responses, bodies: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.Method + " " + r.URL.EscapedPath()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies[k] = body
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		resp, ok := f.responses[k]
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "not_found", "message": "no fake response for " + k}})
			return
		}
		if e, ok := resp.(*apierr.Error); ok {
			w.WriteHeader(e.Status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": e})
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) body(k string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[k]
}

type runOpts struct {
	stdin  string
	json   bool
	secret []string // answers to hidden prompts; nil: no terminal
}

// run executes the CLI logged in to the fake server.
func (f *fakeAPI) run(o runOpts, args ...string) (stdout, stderr string, err error) {
	f.t.Helper()
	dir := f.t.TempDir()
	file := &credentials.File{Default: f.srv.URL, Servers: map[string]*credentials.Login{f.srv.URL: {Token: "session"}}}
	if err := file.Save(filepath.Join(dir, "forge-pages", "credentials.json")); err != nil {
		f.t.Fatal(err)
	}
	env := map[string]string{"XDG_CONFIG_HOME": dir}
	var out, errOut bytes.Buffer
	g := &Globals{Stdin: strings.NewReader(o.stdin), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
	if o.secret != nil {
		answers := o.secret
		g.Choose = func(string, []Choice) (string, error) { return "", errors.New("unexpected pick") }
		g.ReadSecret = func(prompt string) (string, error) {
			if len(answers) == 0 {
				return "", errAborted
			}
			a := answers[0]
			answers = answers[1:]
			return a, nil
		}
	}
	if o.json {
		args = append([]string{"--json"}, args...)
	}
	root := NewRoot(g)
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func errCode(err error) string {
	if e, ok := apierr.As(err); ok {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

var (
	publicAccess  = map[string]any{"configured": "public", "effective": "public", "source": "project"}
	privateAccess = map[string]any{"configured": "private", "effective": "private", "source": "project"}
)

func TestPreviewSetAccess(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"PUT /api/v1/projects/docs/previews/42/access": map[string]any{
			"access":             map[string]any{"configured": "password", "effective": "password", "source": "preview", "pending": true},
			"generated_password": "maple-orbit-sunny",
		},
	})

	// Generated: shown once, alone with --quiet.
	out, _, err := f.run(runOpts{}, "preview", "set", "docs", "42", "--access", "password", "--generate-password")
	if err != nil {
		t.Fatal(err)
	}
	if b := f.body("PUT /api/v1/projects/docs/previews/42/access"); b["mode"] != "password" || b["generate_password"] != true || b["password"] != nil {
		t.Fatalf("body %+v", b)
	}
	for _, want := range []string{"pr-42 of docs: password, set here; pending until the first deploy", "shown only once", "maple-orbit-sunny"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	out, _, err = f.run(runOpts{}, "-q", "preview", "set", "docs", "pr-42", "--access", "password", "--generate-password")
	if err != nil || out != "maple-orbit-sunny\n" {
		t.Fatalf("quiet: %q %v", out, err)
	}
	out, _, err = f.run(runOpts{json: true}, "preview", "set", "docs", "42", "--access", "password", "--generate-password")
	var res map[string]any
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || res["generated_password"] != "maple-orbit-sunny" || res["access"] == nil {
		t.Fatalf("json: %s %v", out, err)
	}

	// From stdin: one trailing newline is dropped, nothing else.
	if _, _, err := f.run(runOpts{stdin: "correct horse battery \n"}, "preview", "set", "docs", "42", "--access", "password", "--password-stdin"); err != nil {
		t.Fatal(err)
	}
	if b := f.body("PUT /api/v1/projects/docs/previews/42/access"); b["password"] != "correct horse battery " || b["generate_password"] != nil {
		t.Fatalf("stdin body %+v", b)
	}

	// Prompted twice without echo.
	if _, _, err := f.run(runOpts{secret: []string{"s3cret-pass", "s3cret-pass"}}, "preview", "set", "docs", "42", "--access", "password"); err != nil {
		t.Fatal(err)
	}
	if b := f.body("PUT /api/v1/projects/docs/previews/42/access"); b["password"] != "s3cret-pass" {
		t.Fatalf("prompt body %+v", b)
	}

	// Inherit drops the override and needs no password.
	f.responses["PUT /api/v1/projects/docs/previews/42/access"] = map[string]any{"access": map[string]any{"configured": "inherit", "effective": "private", "source": "project"}}
	out, _, err = f.run(runOpts{}, "preview", "set", "docs", "42", "--access", "inherit")
	if err != nil || !strings.Contains(out, "private, inherited from the project") {
		t.Fatalf("inherit: %q %v", out, err)
	}
	if b := f.body("PUT /api/v1/projects/docs/previews/42/access"); b["mode"] != "inherit" || len(b) != 1 {
		t.Fatalf("inherit body %+v", b)
	}
}

func TestPasswordInputErrors(t *testing.T) {
	f := newFakeAPI(t, map[string]any{"PUT /api/v1/projects/docs/previews/42/access": map[string]any{"access": publicAccess}})
	set := []string{"preview", "set", "docs", "42"}
	for _, tc := range []struct {
		name string
		o    runOpts
		args []string
		code string
	}{
		{"both sources", runOpts{stdin: "password1\n"}, []string{"--access", "password", "--password-stdin", "--generate-password"}, "conflicting_password_sources"},
		{"plaintext argument", runOpts{}, []string{"--access", "password", "--password", "hunter22"}, "password_argument"},
		{"source without password mode", runOpts{}, []string{"--access", "private", "--generate-password"}, "password_not_allowed"},
		{"no terminal", runOpts{}, []string{"--access", "password"}, "password_required"},
		{"empty stdin", runOpts{stdin: "\n"}, []string{"--access", "password", "--password-stdin"}, "password_required"},
		{"too short", runOpts{stdin: "short\n"}, []string{"--access", "password", "--password-stdin"}, "password_too_short"},
		{"too long", runOpts{stdin: strings.Repeat("x", 300)}, []string{"--access", "password", "--password-stdin"}, "password_too_long"},
		{"mismatch", runOpts{secret: []string{"password-one", "password-two"}}, []string{"--access", "password"}, "password_mismatch"},
		{"cancelled", runOpts{secret: []string{}}, []string{"--access", "password"}, errAborted.Error()},
		{"unknown mode", runOpts{}, []string{"--access", "secret"}, "invalid_access_mode"},
		{"missing mode", runOpts{}, nil, "missing_access"},
		{"bad number", runOpts{}, nil, `preview number must be a positive number, got "0"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, set...), tc.args...)
			if tc.name == "bad number" {
				args = []string{"preview", "set", "docs", "0", "--access", "public"}
			}
			f.bodies = map[string]map[string]any{}
			_, _, err := f.run(tc.o, args...)
			if errCode(err) != tc.code {
				t.Fatalf("error %v (%s), want %s", err, errCode(err), tc.code)
			}
			if f.body("PUT /api/v1/projects/docs/previews/42/access") != nil {
				t.Fatal("the request was sent")
			}
		})
	}
}

func TestProjectSetAccess(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"PATCH /api/v1/projects/docs": map[string]any{
			"name": "docs", "forge": "github.com", "repo": "acme/docs", "production_access": publicAccess,
			"preview_access":   map[string]any{"configured": "password", "effective": "password", "source": "project", "warnings": []string{"previews of a private repo"}},
			"preview_password": "maple-orbit-sunny",
		},
	})
	out, _, err := f.run(runOpts{}, "project", "set", "docs", "--production-access", "public", "--preview-access", "password", "--generate-password")
	if err != nil {
		t.Fatal(err)
	}
	b := f.body("PATCH /api/v1/projects/docs")
	if pa, _ := b["production_access"].(map[string]any); pa["mode"] != "public" || pa["generate_password"] != nil {
		t.Fatalf("production %+v", b)
	}
	if pa, _ := b["preview_access"].(map[string]any); pa["mode"] != "password" || pa["generate_password"] != true {
		t.Fatalf("preview %+v", b)
	}
	if b["production_branch"] != nil {
		t.Fatalf("branch sent: %+v", b)
	}
	for _, want := range []string{"Production access:  public, set here", "Preview access:     password, set here", "maple-orbit-sunny", "⚠ previews of a private repo"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"--production-access", "password", "--preview-access", "password", "--generate-password"}, "one_password_target"},
		{[]string{"--production-access", "public", "--generate-password"}, "password_not_allowed"},
		{[]string{"--production-branch", "main", "--password", "x"}, "password_argument"},
		{[]string{"--production-access", "everyone"}, "invalid_access_mode"},
		{[]string{"--production-branch", "main", "--preview-access="}, "invalid_access_mode"},
		{[]string{"--production-access", " "}, "invalid_access_mode"},
		{nil, "nothing_to_set"},
	} {
		f.bodies = map[string]map[string]any{}
		if _, _, err := f.run(runOpts{}, append([]string{"project", "set", "docs"}, tc.args...)...); errCode(err) != tc.code {
			t.Errorf("%v: %v, want %s", tc.args, err, tc.code)
		}
		if f.body("PATCH /api/v1/projects/docs") != nil {
			t.Errorf("%v: the request was sent", tc.args)
		}
	}
}

func TestProjectCreate(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"POST /api/v1/projects": map[string]any{"name": "docs", "forge": "github.com", "repo": "acme/docs", "production_access": publicAccess, "preview_access": privateAccess},
	})
	out, _, err := f.run(runOpts{}, "project", "create", "github.com/acme/docs", "--preview-access", "private", "--production-branch", "main")
	if err != nil {
		t.Fatal(err)
	}
	b := f.body("POST /api/v1/projects")
	if b["repo"] != "github.com/acme/docs" || b["production_branch"] != "main" || b["production_access"] != nil {
		t.Fatalf("body %+v", b)
	}
	if pa, _ := b["preview_access"].(map[string]any); pa["mode"] != "private" {
		t.Fatalf("body %+v", b)
	}
	if !strings.Contains(out, "Registered docs (github.com/acme/docs)") || !strings.Contains(out, "Preview access:     private, set here") {
		t.Fatalf("output %q", out)
	}
	if _, _, err := f.run(runOpts{}, "project", "create"); errCode(err) != "missing_argument" {
		t.Fatalf("missing repo: %v", err)
	}
	// An explicitly empty mode must not register the project with the server default.
	f.bodies = map[string]map[string]any{}
	if _, _, err := f.run(runOpts{}, "project", "create", "github.com/acme/docs", "--production-access="); errCode(err) != "invalid_access_mode" {
		t.Fatalf("empty access: %v", err)
	}
	if len(f.bodies) != 0 {
		t.Fatal("empty access sent a request")
	}
}

func TestProjectShowAccess(t *testing.T) {
	yes := true
	f := newFakeAPI(t, map[string]any{
		"GET /api/v1/projects/docs": map[string]any{
			"name": "docs", "forge": "github.com", "repo": "acme/docs", "permission": "read", "repo_private": yes,
			"production_access": map[string]any{"configured": "public", "effective": "public", "source": "project", "warnings": []string{"production is public, but github.com/acme/docs is private"}},
			"preview_access":    map[string]any{"configured": "inherit", "effective": "public", "source": "server"},
		},
		"GET /api/v1/projects/docs/access": map[string]any{
			"project": "docs", "repo_private": true, "production": publicAccess, "previews": privateAccess,
			"override_count": 1,
		},
		"GET /api/v1/projects/docs/previews": map[string]any{
			"page": 1, "page_size": 25, "total": 1, "items": []map[string]any{
				{"number": 42, "access": map[string]any{"configured": "password", "effective": "password", "source": "preview", "pending": true, "pending_expires_at": "2027-01-01T00:00:00Z"}},
			},
		},
		"GET /api/v1/projects": map[string]any{"page": 1, "page_size": 25, "total": 1, "items": []map[string]any{{"name": "docs", "forge": "github.com", "repo": "acme/docs", "permission": "admin", "production_access": publicAccess, "preview_access": map[string]any{"configured": "inherit", "effective": "private", "source": "server"}}}},
	})
	out, _, err := f.run(runOpts{}, "project", "show", "docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Production access:  public, set here", "Preview access:     public, inherited from the server default", "Repository is:      private", "⚠ production is public, but github.com/acme/docs is private"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	out, _, err = f.run(runOpts{}, "project", "access", "docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Previews (default): private, set here", "pr-42", "pending, expires 2027-01-01"} {
		if !strings.Contains(out, want) {
			t.Errorf("access lacks %q:\n%s", want, out)
		}
	}
	// --json keeps the per-PR overrides the human output lists.
	out, _, err = f.run(runOpts{}, "project", "access", "docs", "--json")
	var raw struct {
		Project   string `json:"project"`
		Overrides []struct {
			Number int64  `json:"number"`
			Mode   string `json:"configured"`
		} `json:"overrides"`
	}
	if err != nil || json.Unmarshal([]byte(out), &raw) != nil || raw.Project != "docs" || len(raw.Overrides) != 1 || raw.Overrides[0].Number != 42 || raw.Overrides[0].Mode != "password" {
		t.Fatalf("access --json: %v\n%s", err, out)
	}
	out, _, err = f.run(runOpts{}, "project", "list")
	if err != nil || !strings.Contains(out, "PRODUCTION ACCESS") || !strings.Contains(out, "private (server default)") {
		t.Fatalf("list: %q %v", out, err)
	}
}

func TestTokenCreateScopes(t *testing.T) {
	f := newFakeAPI(t, map[string]any{
		"POST /api/v1/projects/github.com%2Facme%2Fdocs/tokens": map[string]any{
			"id": 7, "repo": "github.com/acme/docs", "scopes": []string{"preview:read"}, "preview": 42, "token": "fp_secret",
		},
	})
	out, _, err := f.run(runOpts{}, "token", "create", "github.com/acme/docs", "--scope", "preview:read", "--preview", "42", "--expires", "7d")
	if err != nil {
		t.Fatal(err)
	}
	b := f.body("POST /api/v1/projects/github.com%2Facme%2Fdocs/tokens")
	if b["preview"] != float64(42) || b["expires"] != "7d" || b["allow_production"] != nil {
		t.Fatalf("body %+v", b)
	}
	if s, _ := b["scopes"].([]any); len(s) != 1 || s[0] != "preview:read" {
		t.Fatalf("scopes %+v", b["scopes"])
	}
	if !strings.Contains(out, "preview:read, only pr-42") || !strings.Contains(out, "fp_secret") || !strings.Contains(out, "final hostname") {
		t.Fatalf("output %q", out)
	}

	// Repeated and comma-separated scopes; without --scope the CLI asks for preview:deploy itself.
	if _, _, err := f.run(runOpts{}, "token", "create", "github.com/acme/docs", "--scope", "preview:deploy,production:deploy", "--scope", "preview:deploy"); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.body("POST /api/v1/projects/github.com%2Facme%2Fdocs/tokens")["scopes"].([]any); len(s) != 2 {
		t.Fatalf("scopes %+v", s)
	}
	if _, _, err := f.run(runOpts{}, "token", "create", "github.com/acme/docs"); err != nil {
		t.Fatal(err)
	}
	if b := f.body("POST /api/v1/projects/github.com%2Facme%2Fdocs/tokens"); b["expires"] != "365d" || b["preview"] != nil {
		t.Fatalf("default body %+v", b)
	} else if s, _ := b["scopes"].([]any); len(s) != 1 || s[0] != "preview:deploy" {
		t.Fatalf("default scopes %+v", b["scopes"])
	}
	out, _, err = f.run(runOpts{}, "-q", "token", "create", "github.com/acme/docs")
	if err != nil || out != "fp_secret\n" {
		t.Fatalf("quiet %q %v", out, err)
	}

	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"--allow-production"}, "obsolete_production_flag"},
		// Explicit but empty or zero values never fall back to a broader token.
		{[]string{"--allow-production=false"}, "obsolete_production_flag"},
		{[]string{"--scope", ""}, "invalid_scope"},
		{[]string{"--scope="}, "invalid_scope"},
		{[]string{"--scope", "preview:read,"}, "invalid_scope"},
		{[]string{"--scope", "preview:read,,preview:deploy"}, "invalid_scope"},
		{[]string{"--preview", "0"}, "invalid_preview"},
		{[]string{"--preview=0", "--scope", "preview:read"}, "invalid_preview"},
		{[]string{"--expires="}, "invalid_expiry"},
		{[]string{"--scope", "admin"}, "invalid_scope"},
		{[]string{"--scope", "production:read", "--preview", "3"}, "invalid_token_scopes"},
		{[]string{"--preview", "-2"}, "invalid_preview"},
	} {
		f.bodies = map[string]map[string]any{}
		if _, _, err := f.run(runOpts{}, append([]string{"token", "create", "github.com/acme/docs"}, tc.args...)...); errCode(err) != tc.code {
			t.Errorf("%v: %v, want %s", tc.args, err, tc.code)
		}
		if len(f.bodies) != 0 {
			t.Errorf("%v: sent a request", tc.args)
		}
	}
}

func TestTokenScopeCompletion(t *testing.T) {
	g := &Globals{Stdout: io.Discard, Stderr: io.Discard, Getenv: os.Getenv}
	root := NewRoot(g)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"__complete", "token", "create", "github.com/acme/docs", "--scope", ""})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"preview:read", "preview:deploy", "production:read", "production:deploy"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("completion lacks %s:\n%s", s, out.String())
		}
	}
	out.Reset()
	root.SetArgs([]string{"__complete", "preview", "set", "docs", "1", "--access", ""})
	if err := root.Execute(); err != nil || !strings.Contains(out.String(), "inherit") || !strings.Contains(out.String(), "password") {
		t.Fatalf("access completion %q %v", out.String(), err)
	}
}
