package server_test

import (
	"cmp"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// Repository discovery searches the caller's linked identities on demand and explains why a
// repository can't be registered, without revealing repositories the caller can't see (spec 12.3).
func TestRepositoryDiscovery(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	sessions := map[string]string{}
	for _, u := range []string{"bob", "dave"} {
		var inv apitypes.Invite
		e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &inv))
		sessions[u] = e.mustLogin(u, inv.Code)
	}
	discover := func(session, query string) map[string]string {
		t.Helper()
		var p wire.RepositoryPage
		e.must(e.call("GET", "/api/v1/repositories?"+query, session, nil, &p))
		if p.Total != len(p.Items) {
			t.Fatalf("%q: %d items of %d", query, len(p.Items), p.Total)
		}
		out := map[string]string{}
		for _, r := range p.Items {
			if _, dup := out[r.Repo]; dup {
				t.Fatalf("%q lists %s twice", query, r.Repo)
			}
			state := "eligible"
			if r.Reason != nil {
				state = string(*r.Reason)
			}
			if r.Eligible != (r.Reason == nil) {
				t.Fatalf("%s: eligible %v with reason %v", r.Repo, r.Eligible, r.Reason)
			}
			if r.CanEnable {
				state += "+can_enable"
			}
			out[r.Repo] = state
		}
		if p.Failures != nil && len(*p.Failures) > 0 {
			out["failures"] = (*p.Failures)[0]
		}
		return out
	}
	want := func(got, want map[string]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}

	// bob writes docs, administers spa in the not yet enabled acme org (which he can't enable) and
	// owns the private notes in his personal namespace, enabled at login.
	want(discover(sessions["bob"], ""), map[string]string{
		"fakeforge/acme/docs": "admin_required",
		"fakeforge/acme/spa":  "namespace_disabled",
		"fakeforge/bob/notes": "eligible",
	})
	// dave sees no repository of anyone else, so nothing is listed or counted.
	want(discover(sessions["dave"], ""), map[string]string{})
	// alice owns acme and may enable it from the list.
	want(discover(alice, "q=acme/"), map[string]string{
		"fakeforge/acme/docs": "namespace_disabled+can_enable",
		"fakeforge/acme/spa":  "namespace_disabled+can_enable",
	})

	// Server state (enabled namespaces, registered projects) is checked on every request; what the
	// forge reports is reused for a few seconds, so a permission change shows up shortly after.
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "docs"})
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["bob"] = "admin"
			}
		}
	})
	want(discover(sessions["bob"], ""), map[string]string{
		"fakeforge/acme/docs": "admin_required",
		"fakeforge/acme/spa":  "eligible",
		"fakeforge/bob/notes": "eligible",
	})
	e.clock.Advance(61 * time.Second) // past the discovery and permission caches
	want(discover(sessions["bob"], ""), map[string]string{
		"fakeforge/acme/docs": "already_registered",
		"fakeforge/acme/spa":  "eligible",
		"fakeforge/bob/notes": "eligible",
	})
	want(discover(sessions["bob"], "eligible=true&namespace=fakeforge/acme"), map[string]string{"fakeforge/acme/spa": "eligible"})

	// A transferred repository shows up once, at its new path and in its new namespace.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "spa" {
				s.Repos[i].Owner = "bob"
			}
		}
	})
	e.clock.Advance(21 * time.Second)
	want(discover(sessions["bob"], ""), map[string]string{
		"fakeforge/acme/docs": "already_registered",
		"fakeforge/bob/spa":   "eligible",
		"fakeforge/bob/notes": "eligible",
	})
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "spa" {
				s.Repos[i].Owner = "acme"
			}
		}
	})
	e.clock.Advance(21 * time.Second)

	// A second identity on the same forge adds what it sees, without duplicates, and an identity
	// the forge no longer accepts is reported while the others still answer.
	if _, err := e.loginAs("carol", "", sessions["bob"]); err != nil {
		t.Fatal(err)
	}
	want(discover(sessions["bob"], "q=fakeforge"), map[string]string{
		"fakeforge/acme/docs": "already_registered",
		"fakeforge/acme/spa":  "eligible",
		"fakeforge/bob/notes": "eligible",
	})
	e.ff.RevokeTokens("carol")
	e.clock.Advance(21 * time.Second) // past what carol's identity reported
	got := discover(sessions["bob"], "q=fakeforge/")
	want(got, map[string]string{
		"fakeforge/acme/docs": "already_registered",
		"fakeforge/acme/spa":  "eligible",
		"fakeforge/bob/notes": "eligible",
		"failures":            cmp.Or(got["failures"], "missing"),
	})
	if got["failures"] != "fakeforge" {
		t.Fatalf("failures %q", got["failures"])
	}
	e.wantErr(e.call("GET", "/api/v1/repositories?sort=namespace", sessions["bob"], nil, nil), 400, "invalid_pagination")
}

// TestDiscoveryCrawlsOncePerCredential: search, filters, sort and paging reuse one crawl of the
// forge, and concurrent requests share a crawl in progress, so a stream of new search terms can't
// spend the caller's forge rate limit.
func TestDiscoveryCrawlsOncePerCredential(t *testing.T) {
	e := newEnv(t, "")
	var crawls atomic.Int64
	ff := e.forge.h
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/user/repos" && r.URL.Query().Get("page") == "1" {
			crawls.Add(1)
		}
		ff.ServeHTTP(w, r)
	})
	alice := e.mustLogin("alice", "")
	for n, query := range []string{"", "q=1", "q=2", "q=acme&sort=forge&order=desc", "page=2&page_size=1", "namespace=fakeforge/acme", "eligible=true"} {
		e.must(e.call("GET", "/api/v1/repositories?"+query, alice, nil, nil))
		if got := crawls.Load(); got != 1 {
			t.Fatalf("request %d (%q): %d crawls", n, query, got)
		}
	}
	e.clock.Advance(21 * time.Second)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v1/repositories?q=%d", e.url, i), nil)
			req.Header.Set("Authorization", "Bearer "+alice)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	if got := crawls.Load(); got != 2 {
		t.Fatalf("%d crawls after the cache expired, want 2", got)
	}
	// Neither does a forge that fails.
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/user/repos" {
			crawls.Add(1)
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		ff.ServeHTTP(w, r)
	})
	e.clock.Advance(21 * time.Second)
	crawls.Store(0)
	for _, query := range []string{"q=1", "q=2"} {
		var p wire.RepositoryPage
		e.must(e.call("GET", "/api/v1/repositories?"+query, alice, nil, &p))
		if p.Failures == nil || len(*p.Failures) != 1 || crawls.Load() != 1 {
			t.Fatalf("%s: failures %v after %d crawls", query, p.Failures, crawls.Load())
		}
	}
}
