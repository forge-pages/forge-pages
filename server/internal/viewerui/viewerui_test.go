package viewerui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// Only the app's routes are pages: the server's own endpoints and callbacks never are.
func TestRoute(t *testing.T) {
	for path, want := range map[string]bool{
		"/auth/viewer/": true, "/auth/viewer/logout": true, "/auth/viewer/logout/": true,
		"/auth/viewer/api/transaction": false, "/auth/viewer/unknown": false, "/auth/viewer/logout/extra": false, "/auth/github.com/callback": false,
	} {
		if route(path) != want {
			t.Errorf("%s: %v, want %v", path, !want, want)
		}
	}
}

// Release and CI builds set VIEWERUI_REQUIRE=1 (make test) so a missing web build fails instead of
// shipping a server whose protected sites cannot show a sign-in page.
func TestEmbeddedBuild(t *testing.T) {
	if !Built() {
		if os.Getenv("VIEWERUI_REQUIRE") == "1" {
			t.Fatal("no viewer UI build embedded: run `make web` (pnpm --filter web build) before compiling")
		}
		t.Skip("viewer UI not built; run `make web`")
	}
	h := Handler()
	rec := get(t, h, http.MethodGet, "/auth/viewer/")
	if rec.Code != http.StatusOK {
		t.Fatalf("index: %d", rec.Code)
	}
	body := rec.Body.String()
	policy := rec.Header().Get("Content-Security-Policy")
	match := regexp.MustCompile(`ngcspnonce="([A-Za-z0-9]+)"`).FindStringSubmatch(rec.Body.String())
	if match == nil || !strings.Contains(policy, "'nonce-"+match[1]+"'") || !strings.HasSuffix(policy, "img-src 'self'") {
		t.Fatalf("unexpected embedded app CSP: %s", policy)
	}
	if !strings.Contains(body, `<base href="/auth/viewer/"`) {
		t.Errorf("index.html lacks the /auth/viewer/ base href")
	}
	// Every script and stylesheet the page references is embedded and served from the same origin.
	refs := regexp.MustCompile(`(?:src|href)="([^"]+\.(?:js|css))"`).FindAllStringSubmatch(body, -1)
	if len(refs) == 0 {
		t.Fatal("index.html references no scripts or styles")
	}
	for _, m := range refs {
		if strings.Contains(m[1], "//") {
			t.Errorf("external asset %q", m[1])
			continue
		}
		if rec := get(t, h, http.MethodGet, Prefix+m[1]); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", m[1], rec.Code)
		}
	}
	// The build must not inline scripts: the CSP allows only same-origin scripts.
	if regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]`).MatchString(body) || strings.Contains(body, "onload=") {
		t.Error("index.html contains inline script, which the Content-Security-Policy blocks")
	}
}

// Routes must match the Angular router so deep links work and nothing else falls back to the app.
func TestRoutesMatchAngular(t *testing.T) {
	src, err := os.ReadFile("../../../web/projects/viewer/src/app/app.routes.ts")
	if err != nil {
		t.Fatal(err)
	}
	var angular []string
	for _, m := range regexp.MustCompile(`path:\s*'([^']*)'`).FindAllStringSubmatch(string(src), -1) {
		if m[1] != "**" {
			angular = append(angular, m[1])
		}
	}
	slices.Sort(angular)
	want := slices.Clone(Routes)
	slices.Sort(want)
	if !slices.Equal(angular, want) {
		t.Errorf("Angular routes %q, viewerui.Routes %q", angular, want)
	}
}
