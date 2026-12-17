package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

func TestServingRules(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	cleanOff := false
	cfg := repoconfig.Repo{
		SPA: true, CleanURLs: &cleanOff, NotFound: "404.html",
		Redirects: []repoconfig.Redirect{{From: "/blog/*", To: "/posts/:splat", Status: 302}},
		Headers:   []repoconfig.HeaderRule{{For: "/assets/*", Set: map[string]string{"Cache-Control": "immutable"}}},
	}
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{Config: cfg}, site{
		"index.html": "app", "404.html": "missing", "assets/app.js": "js", "about.html": "about",
	})
	resp := e.get(spa, "/blog/a/b")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/posts/a/b" {
		t.Fatalf("redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if code, body := e.body(spa, "/some/route"); code != 200 || body != "app" {
		t.Fatalf("spa fallback: %d %q", code, body)
	}
	if code, body := e.body(spa, "/missing.png"); code != 404 || body != "missing" {
		t.Fatalf("asset 404: %d %q", code, body)
	}
	resp = e.get(spa, "/assets/app.js")
	if resp.Header.Get("Cache-Control") != "immutable" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", resp.Header)
	}
	// Unknown host under the base domain, and an unknown custom domain.
	if code, _ := e.body("nope.pages.localhost", "/"); code != 404 {
		t.Fatalf("unknown project = %d", code)
	}
	if code, _ := e.body("www.example.org", "/"); code != 404 {
		t.Fatalf("unknown domain = %d", code)
	}
	// The API is not reachable on site hosts.
	if code, _ := e.body(spa, "/api/v1/server"); code != 200 && code != 404 {
		t.Fatalf("api on site host = %d", code)
	} else if code == 200 {
		if _, body := e.body(spa, "/api/v1/server"); strings.Contains(body, "base_domain") {
			t.Fatal("the API answered on a site host")
		}
	}
}
