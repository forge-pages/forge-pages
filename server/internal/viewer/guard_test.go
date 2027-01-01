package viewer

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func FuzzReturnPath(f *testing.F) {
	for _, raw := range []string{
		"/", "/docs/?q=a%20b&lang=de", "/über", "//other.example/path", "https://other.example/",
		"/%2F%2Fother.example", "/%5Cother.example", "/?q=\\", "/" + strings.Repeat("x", maxReturnPath),
	} {
		f.Add(raw)
	}
	base := &url.URL{Scheme: "https", Host: "site.example"}
	f.Fuzz(func(t *testing.T, raw string) {
		u, err := url.ParseRequestURI(raw)
		if err != nil {
			return
		}
		got := returnPath(&http.Request{URL: u})
		if len(got) > maxReturnPath || !strings.HasPrefix(got, "/") || strings.HasPrefix(got, "//") || strings.ContainsAny(got, "\\\r\n") {
			t.Fatalf("unsafe return path %q", got)
		}
		dst, err := base.Parse(got)
		if err != nil || dst.Scheme != base.Scheme || dst.Host != base.Host {
			t.Fatalf("return path %q changed origin or failed to parse: %v", got, err)
		}
		if want := u.RequestURI(); len(want) <= maxReturnPath && strings.HasPrefix(want, "/") && !strings.HasPrefix(want, "//") && !strings.ContainsAny(want, "\\\r\n") && got != want {
			t.Fatalf("return path %q, want %q", got, want)
		}
	})
}

func TestViewerErrorCSP(t *testing.T) {
	rec := httptest.NewRecorder()
	new(Service).page(rec, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusForbidden, "Denied", "", "", "")
	_, rest, found := strings.Cut(rec.Body.String(), "<style>")
	css, _, closed := strings.Cut(rest, "</style>")
	digest := sha256.Sum256([]byte(css))
	want := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if got := rec.Header().Get("Content-Security-Policy"); !found || !closed || got != want {
		t.Fatalf("unexpected page CSP: %q", got)
	}
}
