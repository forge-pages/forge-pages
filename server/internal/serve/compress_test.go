package serve

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func decode(t *testing.T, encoding string, body []byte) string {
	t.Helper()
	var (
		r   io.Reader = bytes.NewReader(body)
		err error
	)
	switch encoding {
	case "gzip":
		r, err = gzip.NewReader(r)
	case "zstd":
		r, err = zstd.NewReader(r)
	}
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("decoding %q: %v", encoding, err)
	}
	return string(b)
}

func compressionFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t)
	page := strings.Repeat("<p>compress me</p>\n", 5000)
	f.site(t, "docs", 0, repoconfig.Repo{
		Headers: []repoconfig.HeaderRule{
			{For: "/packed.js", Set: map[string]string{"Content-Encoding": "br"}},
			{For: "/fixed.css", Set: map[string]string{"Cache-Control": "public, no-transform"}},
			{For: "/vary.css", Set: map[string]string{"Vary": "Origin", "ETag": `"custom"`}},
		},
	}, map[string]string{
		"index.html": page, "404.html": page, "small.html": "tiny", "packed.js": page, "fixed.css": page,
		"vary.css": page, "photo.png": page, "icon.svg": page,
	})
	return f, page
}

func TestCompression(t *testing.T) {
	f, page := compressionFixture(t)
	for _, tt := range []struct {
		name, target, accept string
		status               int
		encoding, vary       string
	}{
		{"prefers zstd", "/", "gzip, deflate, br, zstd", 200, "zstd", "Accept-Encoding"},
		{"gzip", "/", "gzip", 200, "gzip", "Accept-Encoding"},
		{"weights", "/", "zstd;q=0.5, gzip;q=0.8", 200, "gzip", "Accept-Encoding"},
		{"refused", "/", "zstd;q=0, gzip; q=0.0", 200, "", "Accept-Encoding"},
		{"wildcard", "/", "*", 200, "zstd", "Accept-Encoding"},
		{"wildcard with exception", "/", "zstd;q=0, *;q=0.1", 200, "gzip", "Accept-Encoding"},
		{"prefers identity", "/", "identity, gzip;q=0.5", 200, "", "Accept-Encoding"},
		{"malformed weight", "/", "gzip;q=x", 200, "", "Accept-Encoding"},
		{"not asked for", "/", "", 200, "", "Accept-Encoding"},
		{"unsupported", "/", "br", 200, "", "Accept-Encoding"},
		{"custom 404", "/missing", "gzip", 404, "gzip", "Accept-Encoding"},
		{"svg", "/icon.svg", "gzip", 200, "gzip", "Accept-Encoding"},
		{"keeps vary", "/vary.css", "gzip", 200, "gzip", "Origin, Accept-Encoding"},
		{"image", "/photo.png", "gzip", 200, "", ""},
		{"encoded already", "/packed.js", "gzip, br", 200, "br", ""},
		{"no-transform", "/fixed.css", "gzip", 200, "", ""},
		{"small", "/small.html", "gzip", 200, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := f.get(http.MethodGet, "docs.pages.test", tt.target, "Accept-Encoding", tt.accept)
			h := w.Header()
			if w.Code != tt.status || h.Get("Content-Encoding") != tt.encoding || strings.Join(h.Values("Vary"), ", ") != tt.vary {
				t.Fatalf("got %d, encoding %q, vary %q", w.Code, h.Get("Content-Encoding"), h.Values("Vary"))
			}
			want := page
			if tt.target == "/small.html" {
				want = "tiny"
			}
			if got := decode(t, h.Get("Content-Encoding"), w.Body.Bytes()); got != want {
				t.Fatalf("body has %d bytes, want %d", len(got), len(want))
			}
			compressed := tt.encoding == "gzip" || tt.encoding == "zstd"
			if compressed && (h.Get("Content-Length") != "" || h.Get("Accept-Ranges") != "" || w.Body.Len() > len(page)/10) {
				t.Fatalf("compressed to %d bytes with headers %v", w.Body.Len(), h)
			}
			if weak := strings.HasPrefix(h.Get("ETag"), "W/"); weak != compressed {
				t.Fatalf("ETag %q for encoding %q", h.Get("ETag"), tt.encoding)
			}
		})
	}
}

func TestCompressionKeepsHTTPSemantics(t *testing.T) {
	f, page := compressionFixture(t)
	get := func(method, target string, hdr ...string) *httptest.ResponseRecorder {
		return f.get(method, "docs.pages.test", target, append(hdr, "Accept-Encoding", "gzip")...)
	}
	full := get(http.MethodGet, "/")
	weak := full.Header().Get("ETag")
	strong := strings.TrimPrefix(weak, "W/")

	for _, etag := range []string{weak, strong} {
		w := get(http.MethodGet, "/", "If-None-Match", etag)
		h := w.Header()
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 || h.Get("Content-Encoding") != "" ||
			h.Get("ETag") != weak || h.Get("Vary") != "Accept-Encoding" {
			t.Errorf("If-None-Match %s: %d, %d bytes, %v", etag, w.Code, w.Body.Len(), h)
		}
	}
	if w := get(http.MethodGet, "/", "If-Modified-Since", full.Header().Get("Last-Modified")); w.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since: %d", w.Code)
	}
	if w := get(http.MethodGet, "/", "If-Match", `"other"`); w.Code != http.StatusPreconditionFailed || w.Header().Get("Content-Encoding") != "" || w.Body.Len() != 0 {
		t.Errorf("If-Match: %d %v", w.Code, w.Header())
	}

	w := get(http.MethodGet, "/", "Range", "bytes=3-5")
	if w.Code != http.StatusPartialContent || w.Body.String() != page[3:6] || w.Header().Get("Content-Encoding") != "" || w.Header().Get("ETag") != strong {
		t.Errorf("range: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	// A compressed copy can't be completed with a range of the file.
	if w := get(http.MethodGet, "/", "Range", "bytes=3-5", "If-Range", weak); w.Code != http.StatusOK || w.Body.String() != page {
		t.Errorf("If-Range with the weak validator: %d, %d bytes", w.Code, w.Body.Len())
	}
	if w := get(http.MethodGet, "/", "Range", "bytes=9999999-"); w.Code != http.StatusRequestedRangeNotSatisfiable || w.Header().Get("Content-Encoding") != "" {
		t.Errorf("unsatisfiable range: %d %v", w.Code, w.Header())
	}

	for target, status := range map[string]int{"/": 200, "/missing": 404} {
		g, h := get(http.MethodGet, target), get(http.MethodHead, target)
		if h.Code != status || h.Body.Len() != 0 {
			t.Errorf("HEAD %s: %d, %d bytes", target, h.Code, h.Body.Len())
		}
		for _, name := range []string{"Content-Encoding", "Content-Type", "Content-Length", "ETag", "Vary", "Accept-Ranges"} {
			if g.Header().Get(name) != h.Header().Get(name) {
				t.Errorf("HEAD %s: %s = %q, GET has %q", target, name, h.Header().Get(name), g.Header().Get(name))
			}
		}
	}
}

func TestIncompleteCompressedBodyAborts(t *testing.T) {
	rec := httptest.NewRecorder()
	w := newCompressedWriter(rec, acceptedEncoding([]string{"gzip"}), http.StatusOK)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "half of the f")
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // a panic value, compared like net/http does
			t.Fatalf("recovered %v, want ErrAbortHandler", r)
		}
	}()
	w.finish(1000)
}

func TestHTTPSRedirect(t *testing.T) {
	f := newFixture(t)
	f.site(t, "docs", 0, repoconfig.Repo{}, map[string]string{"index.html": "prod"})
	f.site(t, "docs", 2, repoconfig.Repo{}, map[string]string{"index.html": "pr2"})
	p, err := f.st.GetProjectByName(context.Background(), "docs")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"docs.tool.com", "waiting.tool.com"} {
		f.claim(t, p.ID, d, true)
	}
	f.claim(t, p.ID, "unverified.tool.com", false)
	h := &HTTPSRedirect{
		Store: f.st, BaseDomain: "pages.test", APIHosts: map[string]bool{"api.example": true}, Log: f.h.Log,
		Ready: func(host string) bool { return host != "waiting.tool.com" },
	}
	get := func(method, host, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for host, want := range map[string]string{
		"pages.test": "pages.test", "api.example": "api.example", "Docs.Pages.Test.:80": "docs.pages.test",
		"pr-2.docs.pages.test": "pr-2.docs.pages.test", "docs.tool.com": "docs.tool.com",
	} {
		for _, target := range []string{"/", "/a%20b/c?x=1&y=%2F", "//evil.com/x", "/api/v1/server"} {
			w := get(http.MethodPost, host, target)
			if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "https://"+want+target {
				t.Errorf("%s%s: %d %q", host, target, w.Code, w.Header().Get("Location"))
			}
		}
	}
	for _, host := range []string{
		"", "127.0.0.1", "203.0.113.10:80", "[::1]:80", "localhost", "forge-pages:8080", "nope.pages.test", "pr-3.docs.pages.test",
		"a.b.c.pages.test", "evil.com", "waiting.tool.com", "unverified.tool.com", "docs.pages.test.evil.com",
	} {
		for _, target := range []string{"/", "/healthz", "/api/v1/server"} {
			if w := get(http.MethodGet, host, target); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "There's nothing here") {
				t.Errorf("%q%s: %d %q", host, target, w.Code, w.Body.String())
			}
		}
	}
	if w := get(http.MethodOptions, "pages.test", "*"); w.Code != http.StatusBadRequest {
		t.Errorf("OPTIONS *: %d %q", w.Code, w.Header().Get("Location"))
	}
	h.Port = "8443"
	if w := get(http.MethodGet, "docs.tool.com", "/x"); w.Header().Get("Location") != "https://docs.tool.com:8443/x" {
		t.Errorf("with a port: %q", w.Header().Get("Location"))
	}
}

func TestDirectAccessNeedsLocalHTTP(t *testing.T) {
	f := newFixture(t)
	f.h.LocalHTTP = false
	for _, host := range []string{"127.0.0.1:8443", "[::1]", "localhost", "forge-pages"} {
		if w := f.get(http.MethodGet, host, "/"); w.Code != http.StatusNotFound || w.Body.String() == "api" {
			t.Errorf("%s: %d %q", host, w.Code, w.Body.String())
		}
	}
	if w := f.get(http.MethodGet, "pages.test", "/"); w.Body.String() != "api" {
		t.Errorf("base domain: %d %q", w.Code, w.Body.String())
	}
}

// claim adds a custom domain to a project.
func (f *fixture) claim(t *testing.T, projectID int64, domain string, verified bool) {
	t.Helper()
	ctx := context.Background()
	d, err := f.st.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: projectID, Domain: domain, Challenge: domain})
	if err != nil {
		t.Fatal(err)
	}
	if !verified {
		return
	}
	now := int64(1)
	if _, err := f.st.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge}); err != nil {
		t.Fatal(err)
	}
}
