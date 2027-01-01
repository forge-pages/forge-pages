package server_test

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/managementui"
)

// answer is what a request got: status, content type and body.
type answer struct {
	status      int
	contentType string
	body        string
}

func (e *env) answer(method, host, path string) answer {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.url+path, nil)
	if host != "" {
		req.Host = host
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header.Get("Content-Type"), string(raw)}
}

// TestRouteReservation covers WEB_PLAN 5.1: the dashboard's fallback answers its own routes on the
// public host only, and never shadows the API, its assets, login callbacks, the viewer or sites.
func TestRouteReservation(t *testing.T) {
	e := newEnv(t, "web: {enabled: true}")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	// A site whose files look like dashboard and API routes.
	const domain = "docs.example.org"
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domain: domain}}, site{
		"index.html": "site home", "projects/index.html": "site projects", "api/v1/server": "site file", "login/index.html": "site login",
	})
	e.dns.setCNAME(domain, docs)
	var st apitypes.DomainStatus
	e.must(e.call(http.MethodPost, "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	e.dns.setTXT(st.Domains[0].TXTRecord, st.Domains[0].TXTValue)
	e.must(e.call(http.MethodPost, "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if !st.Domains[0].Verified {
		t.Fatalf("custom domain not verified: %+v", st.Domains)
	}

	built := managementui.Built()
	index := e.answer(http.MethodGet, "", "/")
	nonce := regexp.MustCompile(`ngcspnonce="[^"]+"`)
	sameIndex := func(a answer) bool {
		return nonce.ReplaceAllString(a.body, "") == nonce.ReplaceAllString(index.body, "")
	}
	isApp := func(a answer) bool {
		if !built {
			return a.status == http.StatusServiceUnavailable
		}
		return a.status == http.StatusOK && sameIndex(a) && strings.Contains(a.body, "<fp-root")
	}
	if !isApp(index) {
		t.Fatalf("root: %d %.80s", index.status, index.body)
	}

	t.Run("dashboard routes and deep links", func(t *testing.T) {
		for _, path := range []string{
			"/login", "/projects", "/projects/docs", "/projects/docs/settings", "/projects/docs/deployments/12", "/projects/register/new",
			"/namespaces", "/namespaces/fakeforge/acme", "/namespaces/gitlab.com/acme/web%20team/ops", "/admin/tls/*.pages.localhost",
			"/account/sessions", "/help", "/about", "/projects/",
		} {
			if a := e.answer(http.MethodGet, "", path); !isApp(a) {
				t.Errorf("%s: %d %s %.60s", path, a.status, a.contentType, a.body)
			}
		}
	})

	t.Run("unknown paths are 404", func(t *testing.T) {
		for _, path := range []string{"/nope", "/projects/docs/nope", "/namespaces/fakeforge", "/missing.js", "/admin", "/admin/tls/a/b", "/index.html/x"} {
			a := e.answer(http.MethodGet, "", path)
			if a.status != http.StatusNotFound || strings.Contains(a.body, "<fp-root") {
				t.Errorf("%s: %d %.60s", path, a.status, a.body)
			}
		}
		if a := e.answer(http.MethodPost, "", "/projects"); a.status != http.StatusMethodNotAllowed && a.status != http.StatusNotFound {
			t.Errorf("POST /projects: %d", a.status)
		}
	})

	t.Run("reserved routes", func(t *testing.T) {
		for path, want := range map[string]func(answer) bool{
			"/api/v1/server": func(a answer) bool { return a.status == 200 && strings.Contains(a.body, `"web_enabled": true`) },
			"/api/v1/nope":   func(a answer) bool { return a.status == 404 && strings.Contains(a.body, `"not_found"`) },
			"/api/":          func(a answer) bool { return a.status == 404 && strings.Contains(a.body, `"not_found"`) },
			"/healthz":       func(a answer) bool { return a.status == 200 && !strings.Contains(a.body, "<fp-root") },
			// The OAuth callback answers itself: without a login in progress it sends you back to log in.
			"/auth/fakeforge/callback": func(a answer) bool { return a.status == http.StatusSeeOther || a.status == http.StatusBadRequest },
			"/auth/fakeforge/start":    func(a answer) bool { return a.status != 200 || !strings.Contains(a.body, "<fp-root") },
			"/auth/viewer/":            func(a answer) bool { return a.status == 200 && !sameIndex(a) },
			"/auth/viewer/api/nope":    func(a answer) bool { return a.status == 404 && strings.Contains(a.contentType, "json") },
		} {
			if a := e.answer(http.MethodGet, "", path); !want(a) || (built && sameIndex(a)) {
				t.Errorf("%s: %d %s %.80s", path, a.status, a.contentType, a.body)
			}
		}
		if !built {
			return
		}
		asset := regexp.MustCompile(`src="(/[^"]+\.js)"`).FindStringSubmatch(index.body)
		if asset == nil {
			t.Fatal("no script in the index")
		}
		if a := e.answer(http.MethodGet, "", asset[1]); a.status != 200 || !strings.Contains(a.contentType, "javascript") {
			t.Errorf("asset %s: %d %s", asset[1], a.status, a.contentType)
		}
	})

	t.Run("sites and custom domains keep their paths", func(t *testing.T) {
		for _, host := range []string{docs, domain} {
			for path, want := range map[string]string{"/": "site home", "/projects": "site projects", "/api/v1/server": "site file", "/login": "site login"} {
				a := e.answer(http.MethodGet, host, path)
				if a.status == http.StatusMovedPermanently || a.status == http.StatusFound || a.status == http.StatusPermanentRedirect {
					a = e.answer(http.MethodGet, host, path+"/")
				}
				if a.status != 200 || a.body != want {
					t.Errorf("%s%s: %d %.60s", host, path, a.status, a.body)
				}
			}
			if a := e.answer(http.MethodGet, host, "/namespaces/fakeforge/acme"); a.status != 404 || strings.Contains(a.body, "<fp-root") {
				t.Errorf("%s: a dashboard route outside the public host: %d %.60s", host, a.status, a.body)
			}
		}
	})

	t.Run("fallback stays on the public host", func(t *testing.T) {
		// The base domain also answers the API (spec 4), but the dashboard lives on public_url only.
		if a := e.answer(http.MethodGet, e.cfg.BaseDomain, "/"); a.status != 200 || !strings.HasPrefix(a.contentType, "text/plain") || !strings.Contains(a.body, "git pages login") {
			t.Errorf("base domain root: %d %s %.60s", a.status, a.contentType, a.body)
		}
		for _, path := range []string{"/projects", "/login", "/main.js"} {
			if a := e.answer(http.MethodGet, e.cfg.BaseDomain, path); a.status != 404 || strings.Contains(a.body, "<fp-root") {
				t.Errorf("base domain %s: %d %.60s", path, a.status, a.body)
			}
		}
		if a := e.answer(http.MethodGet, e.cfg.BaseDomain, "/api/v1/server"); a.status != 200 {
			t.Errorf("base domain API: %d", a.status)
		}
		// A project can't take a reserved name that would put it on the public host.
		for _, name := range []string{"api", "www"} {
			if a := e.answer(http.MethodGet, name+"."+e.cfg.BaseDomain, "/projects"); strings.Contains(a.body, "<fp-root") {
				t.Errorf("%s host serves the dashboard", name)
			}
		}
	})
}

// TestRouteReservationDisabled: without the dashboard, the root is a plain text landing and every
// dashboard route is a 404, while the API, viewer and sites keep working.
func TestRouteReservationDisabled(t *testing.T) {
	e := newEnv(t, "web: {enabled: false}")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "site home", "projects/index.html": "site projects"})

	root := e.answer(http.MethodGet, "", "/")
	if root.status != 200 || !strings.HasPrefix(root.contentType, "text/plain") || !strings.Contains(root.body, "git pages login --server "+e.url) {
		t.Fatalf("landing: %d %s %q", root.status, root.contentType, root.body)
	}
	for _, path := range []string{"/login", "/projects", "/projects/docs/settings", "/namespaces/fakeforge/acme", "/main.js", "/nope"} {
		if a := e.answer(http.MethodGet, "", path); a.status != 404 || strings.Contains(a.body, "<fp-root") {
			t.Errorf("%s: %d %.60s", path, a.status, a.body)
		}
	}
	if a := e.answer(http.MethodGet, "", "/api/v1/server"); a.status != 200 || !strings.Contains(a.body, `"web_enabled": false`) {
		t.Errorf("server info: %d %.80s", a.status, a.body)
	}
	if a := e.answer(http.MethodGet, docs, "/projects/"); a.status != 200 || a.body != "site projects" {
		t.Errorf("site: %d %q", a.status, a.body)
	}
	if a := e.answer(http.MethodGet, e.cfg.BaseDomain, "/"); a.status != 200 || !strings.HasPrefix(a.contentType, "text/plain") {
		t.Errorf("base domain landing: %d %s", a.status, a.contentType)
	}
}
