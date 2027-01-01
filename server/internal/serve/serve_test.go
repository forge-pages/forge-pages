package serve

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

type fixture struct {
	h       *Handler
	st      *store.Store
	dataDir string
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "api") })
	return &fixture{
		h:       &Handler{Store: st, Sites: sitestore.New(dataDir), Domains: &domains.Service{Store: st, Log: slog.New(slog.DiscardHandler)}, BaseDomain: "pages.test", API: api, Log: slog.New(slog.DiscardHandler), APIHosts: map[string]bool{"api.example": true}, LocalHTTP: true},
		st:      st,
		dataDir: dataDir,
	}
}

// site creates a project + active deployment. pr=0 means production.
func (f *fixture) site(t testing.TB, name string, pr int, cfg repoconfig.Repo, files map[string]string) int64 {
	t.Helper()
	ctx := context.Background()
	p, err := f.st.GetProjectByName(ctx, name)
	if store.IsNotFound(err) {
		p, err = f.st.CreateProject(ctx, db.CreateProjectParams{Forge: "f", ForgeRepoID: name, RepoPath: "o/" + name, NamespaceID: "1", NamespacePath: "o", Name: name})
	}
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	env := "production"
	var prn *int64
	if pr > 0 {
		env = "pr-" + strconv.Itoa(pr)
		n := int64(pr)
		prn = &n
	}
	id, err := f.st.ReserveDeploymentID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.st.CreateDeployment(ctx, db.CreateDeploymentParams{ID: id, ProjectID: p.ID, Environment: env, PreviewNumber: prn, Config: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	dir := f.h.Sites.Dir(d.ID)
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.MkdirAll(dir, 0o755)
	if pr > 0 {
		_, err = f.st.UpsertPreview(ctx, db.UpsertPreviewParams{ProjectID: p.ID, Number: int64(pr), ActiveDeploymentID: &d.ID})
	} else {
		err = f.st.SetProjectActiveDeployment(ctx, db.SetProjectActiveDeploymentParams{ActiveDeploymentID: &d.ID, ID: p.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}

func (f *fixture) get(method, host, target string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func TestServingRules(t *testing.T) {
	f := newFixture(t)
	f.site(t, "docs", 0, repoconfig.Repo{
		NotFound: "custom404.html",
		Redirects: []repoconfig.Redirect{
			{From: "/blog/*", To: "/posts/:splat", Status: 301},
			{From: "/old-page", To: "https://example.org/new", Status: 302},
			{From: "/u/:user/profile", To: "/people/:user", Status: 307},
			{From: "/index.html", To: "/should-not-shadow-files", Status: 308},
		},
		Headers: []repoconfig.HeaderRule{
			{For: "/assets/*", Set: map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}},
			{For: "/*", Set: map[string]string{"X-Frame-Options": "DENY"}},
			{For: "/assets/special.css", Set: map[string]string{"X-Frame-Options": "SAMEORIGIN"}},
		},
	}, map[string]string{
		"index.html":          "home",
		"about.html":          "about",
		"guide/index.html":    "guide",
		"empty/.keep":         "",
		"assets/app.js":       "js",
		"assets/special.css":  "css",
		"custom404.html":      "custom 404",
		"weird name.txt":      "space",
		"posts/hello.html":    "hello",
		"data.json":           `{"a":1}`,
		"nested/deep/x.html":  "x",
		"nested/deep/y/a.txt": "a",
	})
	f.site(t, "app", 0, repoconfig.Repo{SPA: true, CleanURLs: new(bool)}, map[string]string{
		"index.html": "spa-shell", "about.html": "about", "main.js": "js",
	})
	f.site(t, "app", 3, repoconfig.Repo{}, map[string]string{"index.html": "preview-3"})
	f.site(t, "bare", 0, repoconfig.Repo{}, map[string]string{"index.html": "bare"})

	type want struct {
		status   int
		body     string
		location string
		headers  map[string]string
	}
	tests := []struct {
		name, host, target string
		want               want
	}{
		{"redirect splat", "docs.pages.test", "/blog/2024/post", want{status: 301, location: "/posts/2024/post"}},
		{"redirect splat keeps query", "docs.pages.test", "/blog/x?y=1", want{status: 301, location: "/posts/x?y=1"}},
		{"redirect external", "docs.pages.test", "/old-page", want{status: 302, location: "https://example.org/new"}},
		{"redirect param", "docs.pages.test", "/u/alice/profile", want{status: 307, location: "/people/alice"}},
		{"redirects win over files", "docs.pages.test", "/index.html", want{status: 308, location: "/should-not-shadow-files"}},
		{"root index", "docs.pages.test", "/", want{status: 200, body: "home"}},
		{"exact file", "docs.pages.test", "/about.html", want{status: 200, body: "about"}},
		{"dir slash redirect", "docs.pages.test", "/guide?x=1", want{status: 301, location: "/guide/?x=1"}},
		{"dir index", "docs.pages.test", "/guide/", want{status: 200, body: "guide"}},
		{"dir without index", "docs.pages.test", "/empty/", want{status: 404, body: "custom 404"}},
		{"clean url", "docs.pages.test", "/about", want{status: 200, body: "about"}},
		{"clean url nested", "docs.pages.test", "/nested/deep/x", want{status: 200, body: "x"}},
		{"clean url not with slash", "docs.pages.test", "/about/", want{status: 404, body: "custom 404"}},
		{"encoded path", "docs.pages.test", "/weird%20name.txt", want{status: 200, body: "space"}},
		{"traversal", "docs.pages.test", "/../../etc/passwd", want{status: 404, body: "custom 404"}},
		{"custom 404", "docs.pages.test", "/missing", want{status: 404, body: "custom 404"}},
		{"no spa without flag", "docs.pages.test", "/route/x", want{status: 404, body: "custom 404"}},
		{"content type", "docs.pages.test", "/data.json", want{status: 200, headers: map[string]string{"Content-Type": "application/json"}}},
		{"default cache-control", "docs.pages.test", "/about.html", want{status: 200, headers: map[string]string{"Cache-Control": "public, max-age=0, must-revalidate", "X-Frame-Options": "DENY"}}},
		{"header rule", "docs.pages.test", "/assets/app.js", want{status: 200, headers: map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}}},
		{"later header rule wins", "docs.pages.test", "/assets/special.css", want{status: 200, headers: map[string]string{"X-Frame-Options": "SAMEORIGIN"}}},
		{"no robots tag on production", "docs.pages.test", "/", want{status: 200, headers: map[string]string{"X-Robots-Tag": ""}}},
		{"spa fallback", "app.pages.test", "/some/route", want{status: 200, body: "spa-shell"}},
		{"spa clean urls off", "app.pages.test", "/about", want{status: 200, body: "spa-shell"}},
		{"spa ignores extensions", "app.pages.test", "/missing.js", want{status: 404}},
		{"preview", "pr-3.app.pages.test", "/", want{status: 200, body: "preview-3", headers: map[string]string{"X-Robots-Tag": "noindex"}}},
		{"preview 404 has robots", "pr-3.app.pages.test", "/nope", want{status: 404, headers: map[string]string{"X-Robots-Tag": "noindex"}}},
		{"unknown preview", "pr-4.app.pages.test", "/", want{status: 404, body: "There's nothing here"}},
		{"unknown project", "nope.pages.test", "/", want{status: 404, body: "There's nothing here"}},
		{"builtin 404", "bare.pages.test", "/missing", want{status: 404, body: "There's nothing here"}},
		{"invalid host", "a.b.c.pages.test", "/", want{status: 404}},
		{"base domain is api", "pages.test", "/", want{status: 200, body: "api"}},
		{"api host", "api.example", "/", want{status: 200, body: "api"}},
		{"ip is api", "127.0.0.1:8080", "/healthz", want{status: 200, body: "api"}},
		{"unknown custom domain", "docs.tool.com", "/", want{status: 404}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.get(http.MethodGet, tt.host, tt.target)
			if w.Code != tt.want.status {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tt.want.status, w.Body.String())
			}
			if tt.want.body != "" && !strings.Contains(w.Body.String(), tt.want.body) {
				t.Fatalf("body = %q, want %q", w.Body.String(), tt.want.body)
			}
			if tt.want.location != "" && w.Header().Get("Location") != tt.want.location {
				t.Fatalf("location = %q, want %q", w.Header().Get("Location"), tt.want.location)
			}
			for k, v := range tt.want.headers {
				if got := w.Header().Get(k); !strings.HasPrefix(got, v) || (v == "" && got != "") {
					t.Fatalf("header %s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestConditionalRangeAndMethods(t *testing.T) {
	f := newFixture(t)
	f.site(t, "docs", 0, repoconfig.Repo{}, map[string]string{"index.html": "0123456789"})
	w := f.get(http.MethodGet, "docs.pages.test", "/")
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Last-Modified") == "" {
		t.Fatal("missing validators")
	}
	if w := f.get(http.MethodGet, "docs.pages.test", "/", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: %d", w.Code)
	}
	w = f.get(http.MethodGet, "docs.pages.test", "/index.html", "Range", "bytes=2-4")
	if w.Code != http.StatusPartialContent || w.Body.String() != "234" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
	if w := f.get(http.MethodHead, "docs.pages.test", "/"); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %q", w.Code, w.Body.String())
	}
	if w := f.get(http.MethodPost, "docs.pages.test", "/"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", w.Code)
	}
}

func TestCustomDomain(t *testing.T) {
	f := newFixture(t)
	f.site(t, "docs", 0, repoconfig.Repo{}, map[string]string{"index.html": "prod"})
	f.site(t, "docs", 2, repoconfig.Repo{}, map[string]string{"index.html": "pr2"})
	ctx := context.Background()
	p, _ := f.st.GetProjectByName(ctx, "docs")
	d, err := f.st.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "docs.tool.com", Challenge: "docs-test"})
	if err != nil {
		t.Fatal(err)
	}
	if w := f.get(http.MethodGet, "docs.tool.com", "/"); w.Code != 404 {
		t.Fatalf("unverified domain served: %d", w.Code)
	}
	now := int64(1)
	if _, err := f.st.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge}); err != nil {
		t.Fatal(err)
	}
	if w := f.get(http.MethodGet, "Docs.Tool.Com:443", "/"); w.Code != 200 || w.Body.String() != "prod" {
		t.Fatalf("custom domain: %d %q", w.Code, w.Body.String())
	}
}

func TestRedirectToPrimaryDomain(t *testing.T) {
	f := newFixture(t)
	f.h.Scheme = "http"
	f.site(t, "docs", 0, repoconfig.Repo{
		Redirects: []repoconfig.Redirect{{From: "/old", To: "/new"}},
	}, map[string]string{"index.html": "prod"})
	f.site(t, "docs", 2, repoconfig.Repo{}, map[string]string{"index.html": "pr2"})
	ctx := context.Background()
	p, _ := f.st.GetProjectByName(ctx, "docs")
	claim := func(domain string, position int64) db.Domain {
		d, err := f.st.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: domain, Position: position, Challenge: domain})
		if err != nil {
			t.Fatal(err)
		}
		now := int64(1)
		if d, err = f.st.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	claim("www.tool.com", 1)

	// Without a primary, www serves the site.
	if w := f.get(http.MethodGet, "www.tool.com", "/"); w.Code != 200 || w.Body.String() != "prod" {
		t.Fatalf("www without a primary: %d %q", w.Code, w.Body.String())
	}

	primary := claim("tool.com", 0)
	for _, tc := range []struct{ method, target, location string }{
		{http.MethodGet, "/", "http://tool.com/"},
		{http.MethodHead, "/a%20b/c?x=1&y=%2F", "http://tool.com/a%20b/c?x=1&y=%2F"},
		// The redirect to the primary runs before the repo's own redirect rules.
		{http.MethodGet, "/old", "http://tool.com/old"},
	} {
		w := f.get(tc.method, "WWW.tool.com.", tc.target)
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
		if w.Code != http.StatusFound || w.Header().Get("Location") != tc.location {
			t.Errorf("%s %s: %d %q, want 302 %q", tc.method, tc.target, w.Code, w.Header().Get("Location"), tc.location)
		}
	}
	if w := f.get(http.MethodPost, "www.tool.com", "/"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
	for host, want := range map[string]string{"tool.com": "prod", "docs.pages.test": "prod", "pr-2.docs.pages.test": "pr2"} {
		if w := f.get(http.MethodGet, host, "/"); w.Code != 200 || w.Body.String() != want {
			t.Errorf("%s: %d %q, want %q", host, w.Code, w.Body.String(), want)
		}
	}

	// Once the primary is released, www serves the site again.
	if err := f.st.ReleaseDomain(ctx, primary.ID); err != nil {
		t.Fatal(err)
	}
	if w := f.get(http.MethodGet, "www.tool.com", "/"); w.Code != 200 || w.Body.String() != "prod" {
		t.Fatalf("www after the primary is released: %d %q", w.Code, w.Body.String())
	}
}

// certs are the custom domains with a usable certificate.
type certs map[string]bool

func (c certs) Ready(domain string) bool { return c[domain] }
func (c certs) Changed()                 {}

func TestCustomDomainsNeedACertificate(t *testing.T) {
	f := newFixture(t)
	ready := certs{}
	f.h.Domains.TLS = ready
	f.site(t, "docs", 0, repoconfig.Repo{}, map[string]string{"index.html": "prod"})
	ctx := context.Background()
	p, _ := f.st.GetProjectByName(ctx, "docs")
	for i, domain := range []string{"new.com", "alias.com", "old.com"} {
		if _, err := f.st.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: domain, Position: int64(i), Challenge: domain}); err != nil {
			t.Fatal(err)
		}
		now := int64(1)
		if _, err := f.st.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: domain}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.RetainPrimary(ctx, db.RetainPrimaryParams{Challenge: "old.com", ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	// check compares each host's answer: "site", "404" or the host it redirects to.
	check := func(step string, want map[string]string) {
		t.Helper()
		for host, want := range want {
			w := f.get(http.MethodGet, host, "/guide%2F1?x=1&y=%20")
			got := strconv.Itoa(w.Code)
			switch loc := w.Header().Get("Location"); {
			case w.Code == http.StatusFound:
				got = strings.TrimSuffix(strings.TrimPrefix(loc, "https://"), "/guide%2F1?x=1&y=%20")
				if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("%s: %s: Cache-Control = %q", step, host, cc)
				}
			case f.get(http.MethodGet, host, "/").Body.String() == "prod":
				got = "site"
			}
			if got != want {
				t.Errorf("%s: %s = %q, want %q", step, host, got, want)
			}
		}
		if w := f.get(http.MethodGet, "docs.pages.test", "/"); w.Code != 200 || w.Body.String() != "prod" {
			t.Errorf("%s: standard host: %d", step, w.Code)
		}
	}

	check("no certificates", map[string]string{"new.com": "404", "alias.com": "404", "old.com": "404"})
	ready["alias.com"] = true
	check("alias ready", map[string]string{"new.com": "404", "alias.com": "site", "old.com": "404"})
	ready["old.com"] = true
	check("retained primary ready", map[string]string{"new.com": "404", "alias.com": "old.com", "old.com": "site"})
	ready["new.com"] = true
	check("new primary ready", map[string]string{"new.com": "site", "alias.com": "new.com", "old.com": "new.com"})
	ready["new.com"] = false
	check("new primary expired", map[string]string{"new.com": "404", "alias.com": "site", "old.com": "site"})
	ready["new.com"] = true
	check("new primary recovered", map[string]string{"new.com": "site", "alias.com": "new.com", "old.com": "new.com"})
}

func FuzzServePath(f *testing.F) {
	fx := newFixture(f)
	fx.site(f, "docs", 0, repoconfig.Repo{SPA: true}, map[string]string{"index.html": "home", "a/b.html": "b"})
	// A file outside the deployment that must never be served.
	if err := os.WriteFile(filepath.Join(fx.dataDir, "secret.txt"), []byte("SECRET"), 0o600); err != nil {
		f.Fatal(err)
	}
	for _, s := range []string{"/", "/a/../b", "/%2e%2e/x", "/a//b/", "/..", "/a%00b", "/../../secret.txt", "/a/b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		r, err := http.NewRequest(http.MethodGet, "http://docs.pages.test/", nil)
		if err != nil {
			return
		}
		r.URL.Path = p
		r.Host = "docs.pages.test"
		w := httptest.NewRecorder()
		fx.h.ServeHTTP(w, r)
		if w.Code >= 500 {
			t.Fatalf("path %q: status %d", p, w.Code)
		}
		if strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), "SQLite") {
			t.Fatalf("path %q served a file outside the deployment", p)
		}
	})
}

func TestBuiltin404CSP(t *testing.T) {
	rec := httptest.NewRecorder()
	builtin404(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	_, rest, found := strings.Cut(rec.Body.String(), "<style>")
	css, _, closed := strings.Cut(rest, "</style>")
	digest := sha256.Sum256([]byte(css))
	want := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if got := rec.Header().Get("Content-Security-Policy"); !found || !closed || got != want {
		t.Fatalf("unexpected page CSP: %q", got)
	}
}
