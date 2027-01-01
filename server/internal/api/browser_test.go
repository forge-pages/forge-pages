package api

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// FuzzLocalRoute checks that a login never returns to another site.
func FuzzLocalRoute(f *testing.F) {
	for _, dest := range []string{
		"/projects", "/projects/docs/deployments?page=2", "/namespaces/gitlab.example/acme/web%20team", "/login", "//other.example/projects",
		"https://other.example/projects", "/projects#x", "/\\other.example", "/%5Cother.example", "/projects/%252F", "",
	} {
		f.Add(dest)
	}
	base := &url.URL{Scheme: "https", Host: "pages.example"}
	f.Fuzz(func(t *testing.T, dest string) {
		if !localRoute(dest) {
			return
		}
		u, err := base.Parse(dest)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil {
			t.Fatalf("%q leaves the dashboard: %v, %v", dest, u, err)
		}
	})
}

func TestLocalRoute(t *testing.T) {
	for dest, want := range map[string]bool{
		"/projects": true, "/projects/docs/deployments?page=2": true, "/account/identities": true,
		"//other.example/projects": false, "https://other.example/projects": false, "/projects#x": false, "/\\other.example": false, "/nowhere": false, "": false,
	} {
		if got := localRoute(dest); got != want {
			t.Errorf("localRoute(%q) = %v", dest, got)
		}
	}
}

func TestLoginResultCSP(t *testing.T) {
	rec := httptest.NewRecorder()
	renderResult(rec, http.StatusOK, "confirmation", "")
	_, rest, found := strings.Cut(rec.Body.String(), "<style>")
	css, _, closed := strings.Cut(rest, "</style>")
	digest := sha256.Sum256([]byte(css))
	want := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if got := rec.Header().Get("Content-Security-Policy"); !found || !closed || got != want {
		t.Fatalf("unexpected page CSP: %q", got)
	}
}
