package managementui

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestManagementRoutes(t *testing.T) {
	handler := Handler()
	for _, path := range []string{"/", "/account/sessions", "/projects/register/new", "/projects/docs/deployments/9", "/projects/docs/deployments/9/files", "/namespaces/gitlab.com/org/sub", "/admin/tls/*.pages.test", "/login"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if !Built() {
			if rec.Code != 503 {
				t.Fatalf("%s without build: %d", path, rec.Code)
			}
			continue
		}
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		policy := rec.Header().Get("Content-Security-Policy")
		match := regexp.MustCompile(`ngcspnonce="([A-Za-z0-9]+)"`).FindStringSubmatch(rec.Body.String())
		if match == nil || !strings.Contains(policy, "'nonce-"+match[1]+"'") || !strings.HasSuffix(policy, "img-src 'self' data:") {
			t.Fatalf("unexpected embedded app CSP: %s", policy)
		}
		if !strings.Contains(policy, "frame-ancestors 'none'") || strings.Contains(policy, "script-src 'self' 'unsafe-inline'") {
			t.Fatal(policy)
		}
		if match := regexp.MustCompile(`<script type="importmap">([^<]+)</script>`).FindSubmatch(rec.Body.Bytes()); match != nil {
			digest := sha256.Sum256(match[1])
			if !strings.Contains(policy, "'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'") {
				t.Fatal("missing importmap hash")
			}
		}
	}
	for _, path := range []string{"/api/v1/server", "/auth/viewer/", "/auth/forge/callback", "/projects/docs/other", "/missing.js", "/other"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 404 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
}
