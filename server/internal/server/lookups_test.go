package server_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/creds"
)

// forgeCalls counts requests to the fake forge by method and path, and how many run at once.
type forgeCalls struct {
	mu            sync.Mutex
	paths         map[string]int
	running, most int
}

// countForgeCalls counts from now on. A call to a repository or an organization takes a moment, so
// that concurrent ones overlap.
func (e *env) countForgeCalls() *forgeCalls {
	c := &forgeCalls{paths: map[string]int{}}
	ff := e.forge.h
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.paths[r.Method+" "+r.URL.Path]++
		c.running++
		c.most = max(c.most, c.running)
		c.mu.Unlock()
		if r.Method == http.MethodGet {
			time.Sleep(20 * time.Millisecond)
		}
		ff.ServeHTTP(w, r)
		c.mu.Lock()
		c.running--
		c.mu.Unlock()
	})
	return c
}

// take returns the calls since the last one and the most that ran at once.
func (c *forgeCalls) take() (paths map[string]int, most int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	paths, most = c.paths, c.most
	c.paths, c.most = map[string]int{}, 0
	return paths, most
}

// Lists ask the forge about their rows concurrently, within a limit, and refresh an expired token once.
// A write asks again about its own project only, whatever is cached.
func TestListsAskTheForgeConcurrently(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	var inv apitypes.Invite
	e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &inv))
	bob := e.mustLogin("bob", inv.Code)

	const n = 24
	db := e.srv.Store.DB
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range n {
			r := fakeforge.Repo{ID: int64(71000 + i), Owner: "acme", Name: fmt.Sprintf("p%02d", i), Private: true, Permissions: map[string]string{}}
			if i%2 == 0 {
				r.Permissions["bob"] = "write"
			}
			s.Repos = append(s.Repos, r)
			s.Orgs = append(s.Orgs, fakeforge.Org{ID: int64(72000 + i), Login: fmt.Sprintf("org%02d", i), Members: []string{"bob"}})
		}
		s.Orgs[len(s.Orgs)-1].Owners = []string{"bob"}
	})
	for i := range n {
		if _, err := db.Exec(`INSERT INTO projects (forge, forge_repo_id, repo_path, namespace_id, namespace_path, name, created_at, updated_at, stable_id)
			SELECT forge, ?, ?, forge_namespace_id, path, ?, 1, 1, ? FROM namespaces WHERE path = 'acme'`,
			fmt.Sprint(71000+i), fmt.Sprintf("acme/p%02d", i), fmt.Sprintf("p%02d", i), fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO namespaces (forge, forge_namespace_id, path, kind, enabled_at) VALUES ('fakeforge', ?, ?, 'org', 1)`,
			fmt.Sprint(72000+i), fmt.Sprintf("org%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`UPDATE forge_identities SET token_expiry = 1 WHERE username = 'bob'`); err != nil {
		t.Fatal(err)
	}
	calls := e.countForgeCalls()
	concurrent := func(most int) {
		t.Helper()
		if most < 2 || most > creds.MaxLookups {
			t.Errorf("%d forge calls at once, want 2 to %d", most, creds.MaxLookups)
		}
	}

	var projects []apitypes.Project
	list := func() {
		t.Helper()
		e.must(e.call("GET", "/api/v1/projects", bob, nil, &projects))
		if len(projects) != n/2 {
			t.Fatalf("%d projects, want %d", len(projects), n/2)
		}
		for i, p := range projects {
			if p.Name != fmt.Sprintf("p%02d", 2*i) || p.Permission != "write" {
				t.Fatalf("project %d is %s with %s permission", i, p.Name, p.Permission)
			}
		}
	}
	list()
	paths, most := calls.take()
	concurrent(most)
	if got := paths["POST /login/oauth/access_token"]; got != 1 || len(paths) != n+1 {
		t.Errorf("%d token refreshes, want 1; calls: %v", got, paths)
	}

	// The permission changes on the forge while it is cached: a write sees that.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "p00" {
				s.Repos[i].Permissions["bob"] = "read"
			}
		}
	})
	e.wantErr(e.call("DELETE", "/api/v1/projects/p00/previews/1", bob, nil, nil), 403, "forbidden")
	if paths, _ = calls.take(); len(paths) != 1 || paths["GET /api/v3/repositories/71000"] != 1 {
		t.Errorf("a write asked the forge %v", paths)
	}
	e.must(e.call("GET", "/api/v1/projects", bob, nil, &projects))
	if projects[0].Permission != "read" || projects[1].Permission != "write" {
		t.Errorf("after the write: %s and %s", projects[0].Permission, projects[1].Permission)
	}
	if paths, _ = calls.take(); len(paths) != 0 {
		t.Errorf("the list after a write asked the forge %v", paths)
	}

	var namespaces []apitypes.Namespace
	e.must(e.call("GET", apitypes.NamespacesPath+"?q=fakeforge/org", bob, nil, &namespaces))
	paths, most = calls.take()
	concurrent(most)
	if len(namespaces) != n || len(paths) != n {
		t.Errorf("%d namespaces after %d calls, want %d", len(namespaces), len(paths), n)
	}
	for i, ns := range namespaces {
		if want := i == n-1; ns.Capabilities.Delete != want {
			t.Errorf("%s: can disable %v, want %v", ns.Path, ns.Capabilities.Delete, want)
		}
	}
}
