package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// testApp is an app with the routes "" and "logout" below /auth/viewer/.
func testApp(t *testing.T) *App {
	t.Helper()
	a := New(fstest.MapFS{
		"dist/README.md":                   {Data: []byte("placeholder")},
		"dist/app/index.html":              {Data: []byte(`<!doctype html><base href="/auth/viewer/"><fp-root></fp-root>`)},
		"dist/app/main-SL7N2UBM.js":        {Data: []byte("console.log(1)")},
		"dist/app/styles-4DNQIWVL.css":     {Data: []byte("body{}")},
		"dist/app/favicon.ico":             {Data: []byte("\x00\x00\x01\x00")},
		"dist/app/media/logo-ABCDEFGH.png": {Data: []byte("\x89PNG\r\n\x1a\n")},
	}, "viewer sign-in", "/auth/viewer/", testRoute)
	if !a.Built() {
		t.Fatal("a complete build isn't recognized")
	}
	return a
}

func testRoute(path string) bool {
	return path == "/auth/viewer/" || strings.TrimSuffix(path, "/") == "/auth/viewer/logout"
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestRoutesServeIndex(t *testing.T) {
	h := testApp(t)
	for _, target := range []string{"/auth/viewer/", "/auth/viewer/?t=abc", "/auth/viewer/logout", "/auth/viewer/logout/", "/auth/viewer/logout?host=x"} {
		rec := get(t, h, http.MethodGet, target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<fp-root>") {
			t.Fatalf("%s: %d %q", target, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("%s: Cache-Control %q", target, got)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("%s: Content-Type %q", target, got)
		}
		for _, k := range []string{"Content-Security-Policy", "X-Robots-Tag", "Referrer-Policy", "X-Frame-Options", "X-Content-Type-Options"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s: missing %s", target, k)
			}
		}
	}
}

func TestAssets(t *testing.T) {
	h := testApp(t)
	rec := get(t, h, http.MethodGet, "/auth/viewer/main-SL7N2UBM.js")
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log(1)" {
		t.Fatalf("js: %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Errorf("js Content-Type %q", rec.Header().Get("Content-Type"))
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("hashed asset Cache-Control %q", got)
	}
	etag := rec.Header().Get("ETag")

	// Conditional requests use the content hash.
	req := httptest.NewRequest(http.MethodGet, "/auth/viewer/main-SL7N2UBM.js", nil)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", rec.Code)
	}

	rec = get(t, h, http.MethodGet, "/auth/viewer/favicon.ico")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("favicon: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	rec = get(t, h, http.MethodGet, "/auth/viewer/media/logo-ABCDEFGH.png")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("png: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	rec = get(t, h, http.MethodHead, "/auth/viewer/styles-4DNQIWVL.css")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD: %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

// The SPA fallback is limited to the UI routes: it must never answer for the API, OAuth callbacks,
// unknown paths or anything outside the prefix.
func TestNoFallbackOutsideRoutes(t *testing.T) {
	h := testApp(t)
	for _, target := range []string{
		"/auth/viewer/api/transaction",
		"/auth/viewer/api/",
		"/auth/viewer/unknown",
		"/auth/viewer/logout/extra",
		"/auth/viewer/index.html",
		"/auth/viewer/../viewer/main-SL7N2UBM.js",
		"/auth/viewer",
		"/auth/github.com/callback",
		"/",
		"/main-SL7N2UBM.js",
	} {
		rec := get(t, h, http.MethodGet, target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "<fp-root>") {
			t.Errorf("%s: served the app", target)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s: Cache-Control %q", target, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestMethods(t *testing.T) {
	h := testApp(t)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		rec := get(t, h, m, "/auth/viewer/")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d allow %q", m, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestNotBuilt(t *testing.T) {
	h := New(fstest.MapFS{"dist/README.md": {Data: []byte("x")}}, "viewer sign-in", "/auth/viewer/", testRoute)
	if h.Built() {
		t.Fatal("a tree without index.html counts as built")
	}
	if rec := get(t, h, http.MethodGet, "/auth/viewer/"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("route without build: %d", rec.Code)
	}
	if rec := get(t, h, http.MethodGet, "/auth/viewer/main.js"); rec.Code != http.StatusNotFound {
		t.Errorf("asset without build: %d", rec.Code)
	}
}
