//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// deviceLogin signs a fake-forge user in to the server like `git pages login` and returns the session.
func deviceLogin(t *testing.T, user string) string {
	t.Helper()
	post := func(u string, in, out any) {
		t.Helper()
		b, _ := json.Marshal(in)
		resp, err := http.Post(u, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			t.Fatalf("POST %s: %d", u, resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var start apitypes.LoginStart
	post(publicURL+"/api/v1/auth/device", map[string]string{"forge": "fakeforge"}, &start)
	resp, err := http.PostForm(fakeforge+"/login/device", url.Values{"user_code": {start.UserCode}, "user": {user}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	var poll apitypes.LoginPoll
	eventually(t, 30*time.Second, "device login", func() (bool, string) {
		post(publicURL+"/api/v1/auth/poll", map[string]string{"request_id": start.RequestID}, &poll)
		return poll.Status == apitypes.LoginDone, poll.Status
	})
	return poll.SessionToken
}

// TestCaddyProtectedSite checks a private site through the local TLS proxy: browsers are sent to the
// sign-in page, protected headers survive the proxy, anonymous fetches get 401, and a project token
// with a read scope reads the site through it.
func TestCaddyProtectedSite(t *testing.T) {
	reachable(t, fakeforge+"/healthz")
	if c, err := net.DialTimeout("tcp", "127.0.0.1:443", 2*time.Second); err != nil {
		missingDependency(t, "Caddy not listening on :443")
	} else {
		_ = c.Close()
	}
	enable(t, "fakeforge", "100", "acme", apitypes.NamespaceOrg)
	// The Forgejo tests may own the name "docs" already: refer to the project by its repository and
	// take its host from the deploy.
	const repo = "fakeforge/acme/docs"
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/index.html", []byte("<h1>private docs</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, map[string]string{"FORGE_PAGES_ID_TOKEN": mint(t, "acme/docs", "refs/heads/main")},
		"-q", "deploy", dir, "--server", publicURL, "--production", "--no-comment")
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, out)
	}
	siteURL, err := url.Parse(strings.TrimSpace(out))
	if err != nil || siteURL.Hostname() == "" {
		t.Fatalf("deploy URL %q", out)
	}
	host := siteURL.Hostname()

	// Management through the real CLI with a login session.
	config := t.TempDir()
	if err := os.MkdirAll(filepath.Join(config, "forge-pages"), 0o700); err != nil {
		t.Fatal(err)
	}
	creds := `{"default":"` + publicURL + `","servers":{"` + publicURL + `":{"token":"` + deviceLogin(t, "alice") + `"}}}`
	if err := os.WriteFile(filepath.Join(config, "forge-pages", "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"XDG_CONFIG_HOME": config}
	if out, err := runCLI(t, vars, "project", "set", repo, "--production-access", "private"); err != nil {
		t.Fatalf("project set: %v\n%s", err, out)
	}
	token, err := runCLI(t, vars, "-q", "token", "create", repo, "--scope", "production:read", "--expires", "1d")
	if err != nil {
		t.Fatalf("token create: %v\n%s", err, token)
	}
	token = strings.TrimSpace(token)

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // Caddy's local CA
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, "127.0.0.1:443")
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	get := func(header map[string]string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "https://"+host+"/", nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.Header.Get("Cache-Control") != "private, no-store" || resp.Header.Get("X-Robots-Tag") != "noindex, nofollow, noarchive" {
			t.Fatalf("protected headers through the proxy: %v", resp.Header)
		}
		return resp
	}
	resp := get(map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document", "Accept": "text/html"})
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, publicURL+apitypes.ViewerUIPath+"?tx=") {
		t.Fatalf("navigation: %d %q", resp.StatusCode, loc)
	}
	if resp := get(nil); resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("anonymous fetch: %d %v", resp.StatusCode, resp.Header)
	}
	if resp := get(map[string]string{"Authorization": "Bearer " + token}); resp.StatusCode != http.StatusOK {
		t.Fatalf("read token through the proxy: %d", resp.StatusCode)
	}
	if resp := get(map[string]string{"Authorization": "Bearer fp_invalid"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid token: %d", resp.StatusCode)
	}

	// The sign-in page itself is served from the embedded viewer UI.
	page, err := http.Get(publicURL + apitypes.ViewerUIPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = page.Body.Close()
	if page.StatusCode != http.StatusOK || !strings.Contains(page.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("viewer UI: %d %v", page.StatusCode, page.Header)
	}
}
