//go:build e2e

// Package e2e runs forge-pages in-process on :8080/:8081 against the compose-dev dependency containers:
// Caddy (on-demand TLS for *.pages.localhost), the fake forge, and, with the forgejo profile, a real
// Forgejo with an Actions runner and OIDC.
//
//	make dev-deps-forgejo   # containers + dev/forgejo/setup.sh
//	make e2e                # loads dev/forgejo.local.env, then go test -tags e2e ./server/e2e/...
//
// Tests whose dependency isn't reachable are skipped, so `make dev-deps` alone runs the Caddy and fake
// forge tests. With E2E_REQUIRE=1 (set in CI) a missing dependency fails the test instead.
package e2e

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/server"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

var (
	srv        *server.Server
	fakeforge  = env("FAKEFORGE_URL", "http://localhost:9000")
	forgejoURL = env("FORGEJO_URL", "http://localhost:3000")
	password   = env("PASSWORD", "forge-pages")
)

const (
	publicURL = "http://localhost:8080"
	base      = "pages.localhost"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dataDir, err := os.MkdirTemp("", "forge-pages-e2e-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dataDir)
	yml := fmt.Sprintf(`
public_url: %s
base_domain: %s
listen: ":8080" # Caddy reaches it via host.docker.internal
internal_listen: "127.0.0.1:8081"
data_dir: %s
encryption_key: MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=
gc:
  interval: 5s
forges:
  - host: fakeforge
    type: fake
    url: %s
    oauth: {client_id: forge-pages-e2e, client_secret: e2e}
  - host: localhost:3000
    type: forgejo
    url: %s
    oidc_issuer: %s/api/actions
    oauth:
      client_id: "%s"
      client_secret: "%s"
`, publicURL, base, dataDir, fakeforge, forgejoURL, forgejoURL, os.Getenv("FORGEJO_OAUTH_CLIENT_ID"), os.Getenv("FORGEJO_OAUTH_CLIENT_SECRET"))
	cfg, err := config.Parse([]byte(yml))
	if err != nil {
		panic(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, cancel := context.WithCancel(context.Background())
	srv, err = server.New(ctx, cfg, log, server.Options{})
	if err != nil {
		panic(err)
	}
	defer srv.Close()
	defer cancel()
	public, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: public listener:", err)
		return 1
	}
	defer public.Close()
	internal, err := net.Listen("tcp", cfg.InternalListen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: internal listener:", err)
		return 1
	}
	defer internal.Close()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, server.Listeners{HTTP: public, Internal: internal}) }()
	if err := waitHTTP(publicURL+"/healthz", 15*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: server did not start:", err)
		cancel()
		if err := <-done; err != nil {
			fmt.Fprintln(os.Stderr, "e2e: server:", err)
		}
		return 1
	}
	code := m.Run()
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "e2e: server:", err)
		return 1
	}
	return code
}

func waitHTTP(u string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: time.Second}
	for {
		resp, err := client.Get(u)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// missingDependency skips the test, or fails it when E2E_REQUIRE is set (CI), so a broken dependency
// can't turn the e2e job green by skipping everything.
func missingDependency(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("E2E_REQUIRE") != "" {
		t.Fatalf("E2E_REQUIRE is set but "+format, args...)
	}
	t.Skipf(format, args...)
}

func reachable(t *testing.T, u string) {
	t.Helper()
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(u)
	if err != nil {
		missingDependency(t, "%s not reachable (%v): start the dependency containers", u, err)
	}
	_ = resp.Body.Close()
}

// enable pre-enables a namespace directly in the store (the e2e binary has no devseed tag).
func enable(t *testing.T, forge, id, path, kind string) {
	t.Helper()
	_, err := srv.Store.UpsertNamespace(context.Background(), db.UpsertNamespaceParams{
		Forge: forge, ForgeNamespaceID: id, Path: path, Kind: kind, EnabledAt: time.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
}

// site fetches a site through the public listener, by Host header.
func site(host, path string) (int, string) {
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path, nil)
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func eventually(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		ok, state := cond()
		if ok {
			return
		}
		last = state
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("timed out after %s waiting for %s (last: %s)", timeout, what, last)
}

func mint(t *testing.T, repo, ref string) string {
	t.Helper()
	q := url.Values{"repo": {repo}, "ref": {ref}, "aud": {publicURL}}
	resp, err := http.Get(fakeforge + "/mint?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint: %s", b)
	}
	return string(b)
}

// TestCaddyLocalTLS checks local HTTPS independently of project registration.
func TestCaddyLocalTLS(t *testing.T) {
	reachable(t, fakeforge+"/healthz")
	if c, err := net.DialTimeout("tcp", "127.0.0.1:443", 2*time.Second); err != nil {
		missingDependency(t, "Caddy not listening on :443")
	} else {
		_ = c.Close()
	}
	enable(t, "fakeforge", "1", "alice", "user")
	deployFake(t, mint(t, "alice/blog", "refs/heads/main"), "<h1>tls ok</h1>")

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // Caddy's local CA
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, "127.0.0.1:443")
		},
	}}
	resp, err := client.Get("https://blog." + base + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "tls ok") {
		t.Fatalf("https site: %d %q", resp.StatusCode, b)
	}
	for _, host := range []string{"no-such-project." + base, "pr-999.blog." + base} {
		resp, err := client.Get("https://" + host + "/")
		if err != nil {
			t.Fatalf("local HTTPS for %s: %v", host, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown local site %s returned %d", host, resp.StatusCode)
		}
	}
	conn, err := tls.DialWithDialer(dialer, "tcp", "127.0.0.1:443", &tls.Config{
		ServerName: "outside.example.org", InsecureSkipVerify: true,
	})
	if err == nil {
		_ = conn.Close()
		t.Fatal("local proxy accepted a hostname outside the development namespace")
	}
}

func deployFake(t *testing.T, token, html string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/index.html", []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	// Use the real CLI code path.
	out, err := runCLI(t, map[string]string{"FORGE_PAGES_ID_TOKEN": token}, "deploy", dir, "--server", publicURL, "--production", "--no-comment")
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, out)
	}
}

// ---- Forgejo: real runner, OIDC and PR lifecycle ----

type forgejo struct {
	t    *testing.T
	user string
}

func (f forgejo) do(method, path string, in, out any) error {
	f.t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, forgejoURL+"/api/v1"+path, body)
	req.SetBasicAuth(f.user, password)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, raw)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (f forgejo) must(method, path string, in, out any) {
	f.t.Helper()
	if err := f.do(method, path, in, out); err != nil {
		f.t.Fatal(err)
	}
}

func (f forgejo) putFile(branch, path, content, msg string) {
	f.t.Helper()
	var existing struct {
		SHA string `json:"sha"`
	}
	body := map[string]any{"content": base64.StdEncoding.EncodeToString([]byte(content)), "branch": branch, "message": msg}
	if err := f.do("GET", "/repos/acme/docs/contents/"+path+"?ref="+branch, nil, &existing); err == nil {
		body["sha"] = existing.SHA
		f.must("PUT", "/repos/acme/docs/contents/"+path, body, nil)
		return
	}
	f.must("POST", "/repos/acme/docs/contents/"+path, body, nil)
}

func (f forgejo) comments(n int) []string {
	var cs []struct {
		Body string `json:"body"`
	}
	if err := f.do("GET", fmt.Sprintf("/repos/acme/docs/issues/%d/comments", n), nil, &cs); err != nil {
		return nil
	}
	var out []string
	for _, c := range cs {
		if strings.Contains(c.Body, "<!-- forge-pages:preview -->") {
			out = append(out, c.Body)
		}
	}
	return out
}

func setupForgejo(t *testing.T) forgejo {
	t.Helper()
	reachable(t, forgejoURL+"/api/healthz")
	f := forgejo{t: t, user: "alice"}
	var org struct {
		ID int64 `json:"id"`
	}
	if err := f.do("GET", "/orgs/acme", nil, &org); err != nil {
		missingDependency(t, "Forgejo is not seeded (run dev/forgejo/setup.sh): %v", err)
	}
	enable(t, "localhost:3000", fmt.Sprint(org.ID), "acme", "org")
	return f
}

// TestForgejoProduction pushes to main and waits for the workflow to deploy production.
func TestForgejoProduction(t *testing.T) {
	f := setupForgejo(t)
	marker := fmt.Sprintf("main-%d", time.Now().UnixNano())
	f.putFile("main", "e2e.html", marker, "e2e: production "+marker)
	eventually(t, 5*time.Minute, "the production deploy", func() (bool, string) {
		code, body := site("docs."+base, "/e2e.html")
		return code == 200 && strings.Contains(body, marker), fmt.Sprintf("%d %.80q", code, body)
	})
}

// TestForgejoPullRequest opens a PR and waits for its preview and sticky comment. Closing the PR
// (to keep the dev Forgejo tidy) leaves the preview in place: it expires through the preview TTL.
func TestForgejoPullRequest(t *testing.T) {
	f := setupForgejo(t)
	branch := fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	f.must("POST", "/repos/acme/docs/branches", map[string]string{"new_branch_name": branch, "old_branch_name": "main"}, nil)
	f.putFile(branch, "e2e.html", branch, "e2e: preview "+branch)
	var pr struct {
		Number int `json:"number"`
	}
	f.must("POST", "/repos/acme/docs/pulls", map[string]string{"head": branch, "base": "main", "title": "e2e " + branch}, &pr)
	host := fmt.Sprintf("pr-%d.docs.%s", pr.Number, base)

	eventually(t, 5*time.Minute, "the preview deploy", func() (bool, string) {
		code, body := site(host, "/e2e.html")
		return code == 200 && strings.Contains(body, branch), fmt.Sprintf("%d %.80q", code, body)
	})
	eventually(t, time.Minute, "the preview comment", func() (bool, string) {
		cs := f.comments(pr.Number)
		return len(cs) == 1 && strings.Contains(cs[0], host), fmt.Sprint(cs)
	})
	f.must("PATCH", fmt.Sprintf("/repos/acme/docs/pulls/%d", pr.Number), map[string]string{"state": "closed"}, nil)
}
