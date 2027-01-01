package server_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/api"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/deploytokens"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/repoaccess"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Sizes of the variety fixture's large lists.
const (
	varietyDemoProjects = 60
	varietyInvites      = 30
)

// withTLS answers the API as if the server managed certificates, with tls's canned states. The
// server itself serves local HTTP, so this wires a second API over the same services and routes
// the API host's /api/ requests to it. Call it before any request.
func (e *env) withTLS(tls *fakeTLS) {
	s, discard := e.srv, slog.New(slog.DiscardHandler)
	creds, forges := s.Namespaces.Creds, s.Namespaces.Forges
	observer := &projects.Observer{Store: s.Store, Log: discard, Now: e.clock.Now}
	repos := &repoaccess.Service{Store: s.Store, Creds: creds, Perms: s.Perms, Observer: observer}
	managed := (&api.API{
		Cfg: e.cfg, Store: s.Store, Accounts: s.Accounts, Perms: s.Perms, Observer: observer, Namespaces: s.Namespaces,
		Deploy: s.Deploy, Domains: s.Domains, Access: s.Access, Viewer: s.Viewer, Forges: forges, Log: discard, Now: e.clock.Now,
		Tokens: &deploytokens.Service{Store: s.Store, Repos: repos, Log: discard, Now: e.clock.Now},
		Repos:  repos,
		Auth:   &auth.Authenticator{Accounts: s.Accounts, Creds: creds, Forges: forges, Verifier: s.Verifier, Store: s.Store, Now: e.clock.Now},
		TLS:    tls,
	}).Handler()
	host := strings.TrimPrefix(e.url, "http://")
	e.public.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == host && strings.HasPrefix(r.URL.Path, "/api/") {
			managed.ServeHTTP(w, r)
			return
		}
		s.Public.ServeHTTP(w, r)
	})
}

// varietySetup is a dashboard with the data variety of WEB_PLAN 10.1, for the Playwright "variety"
// mode and TestVarietyFixture. Everyone logs in through the fake forge:
//
//   - alice: instance admin (first account), owns acme on the forge, member of fakeforge/acme.
//   - bob: member; writes acme/docs, administers acme/spa; owned fakeforge/initech, then left it.
//   - carol: member; owns acme and globex on the forge (so she administers acme/docs despite her
//     read grant), member of both.
//   - dave: member; reads the public acme/docs; joined fakeforge/globex as an owner, then lost the
//     role (⚠ no longer owner).
//
// Namespaces: fakeforge/acme (2 members, so an admin can remove one), fakeforge/globex (a member
// warning), fakeforge/initech (orphaned), fakeforge/alice and the other personal namespaces, and
// on a second, display-only forge host gitlab.example the nested groups "acme", "acme/web team" and
// "acme/web team/ops" (no members; only admins see their projects).
//
// Projects: docs (production password, previews private, two production deployments
// (varietyFiles), previews 3
// and 4, a pending password override for preview 7, a project token), spa (production private),
// blog (public), demo-001… (60 projects without deployments, the even ones private on the
// forge), handbook and runbook on gitlab.example. 30 open invites, an alice session that expires
// within the hour, and TLS: a ready base wildcard, a failed docs preview wildcard, a custom domain
// with a renewal problem and a pending one.
func varietySetup(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t, "web: {enabled: true}")
	expires, next := e.clock.Now().Add(60*24*time.Hour), e.clock.Now().Add(time.Hour)
	e.withTLS(&fakeTLS{certs: []apitypes.TLSStatus{
		{Hostname: "*." + e.cfg.BaseDomain, State: apitypes.TLSReady, ExpiresAt: &expires, Kind: apitypes.TLSKindServer},
		{
			Hostname: "*." + docs, State: apitypes.TLSFailed, Kind: apitypes.TLSKindPreviews, Project: "docs", NextAttempt: &next,
			LastError: "The DNS provider rejected the request because API access is turned off for this zone; enable it and retry",
		},
		{Hostname: "www.spa.example", State: apitypes.TLSReady, ExpiresAt: &expires, RenewalError: "rate limited", Kind: apitypes.TLSKindDomain, Project: "spa"},
		{Hostname: "docs.example.org", State: apitypes.TLSPending, Kind: apitypes.TLSKindDomain, Project: "docs"},
	}})
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Orgs {
			if s.Orgs[i].Login == "acme" {
				s.Orgs[i].Owners = append(s.Orgs[i].Owners, "carol")
			}
		}
		s.Orgs = append(s.Orgs,
			fakeforge.Org{ID: 101, Login: "globex", Owners: []string{"carol", "dave"}},
			fakeforge.Org{ID: 102, Login: "initech", Owners: []string{"bob"}},
		)
		for n := 1; n <= varietyDemoProjects; n++ {
			s.Repos = append(s.Repos, fakeforge.Repo{
				ID: int64(2000 + n), Owner: "acme", Name: fmt.Sprintf("demo-%03d", n), Private: n%2 == 0,
				Permissions: map[string]string{"bob": "write", "carol": "read"},
			})
		}
	})

	alice := e.mustLogin("alice", "")
	session := map[string]string{"alice": alice}
	for _, u := range []string{"bob", "carol", "dave"} {
		var inv apitypes.Invite
		e.must(e.call(http.MethodPost, apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	e.enable(alice, "fakeforge/acme")
	e.enable(session["carol"], "fakeforge/acme") // joins
	e.enable(session["carol"], "fakeforge/globex")
	e.enable(session["dave"], "fakeforge/globex")
	e.enable(session["bob"], "fakeforge/initech")
	e.must(e.call(http.MethodDelete, membershipPath("fakeforge/initech"), session["bob"], nil, nil))
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Orgs {
			if s.Orgs[i].Login == "globex" {
				s.Orgs[i].Owners = []string{"carol"}
			}
		}
	})

	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "first"})
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, varietyFiles())
	e.mustDeploy(e.mint("acme/docs", pr(3)), apitypes.DeployRequest{}, site{"index.html": "pr3"})
	e.mustDeploy(e.mint("acme/docs", pr(4)), apitypes.DeployRequest{}, site{"index.html": "pr4"})
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "spa"})
	e.mustDeploy(e.mint("alice/blog", main), apitypes.DeployRequest{}, site{"index.html": "blog"})
	e.putAccess(alice, projectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "correct horse battery"})
	e.putAccess(alice, projectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
	e.putAccess(alice, projectProductionAccessPath("spa"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
	e.putAccess(alice, "/api/v1/projects/docs/previews/7/access", apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "pending preview"})
	e.must(e.call(http.MethodPost, projectTokensPath("docs"), alice, map[string]any{"description": "release pipeline"}, nil))
	for range varietyInvites {
		e.must(e.call(http.MethodPost, apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{}, nil))
	}

	ctx, st, now := context.Background(), e.srv.Store, e.clock.Now().Unix()
	for n := 1; n <= varietyDemoProjects; n++ {
		name := fmt.Sprintf("demo-%03d", n)
		if _, err := st.CreateProject(ctx, db.CreateProjectParams{
			Forge: "fakeforge", ForgeRepoID: fmt.Sprint(2000 + n), RepoPath: "acme/" + name, NamespaceID: "100", NamespacePath: "acme",
			Name: name, ProductionBranch: "main", CreatedAt: now - int64(n)*3600, UpdatedAt: now - int64(n)*3600,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, path := range []string{"acme", "acme/web team", "acme/web team/ops"} {
		if _, err := st.UpsertNamespace(ctx, db.UpsertNamespaceParams{
			Forge: "gitlab.example", ForgeNamespaceID: fmt.Sprint(500 + i), Path: path, Kind: "org", EnabledAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range []struct{ name, ns string }{{"handbook", "acme/web team/ops"}, {"runbook", "acme/web team"}} {
		if _, err := st.CreateProject(ctx, db.CreateProjectParams{
			Forge: "gitlab.example", ForgeRepoID: fmt.Sprint(600 + i), RepoPath: p.ns + "/" + p.name, NamespaceID: fmt.Sprint(501 + 1 - i),
			NamespacePath: p.ns, Name: p.name, ProductionBranch: "main", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var me apitypes.Me
	e.must(e.call(http.MethodGet, apitypes.MePath, alice, nil, &me))
	// Display only: nobody holds this session's token.
	if _, err := st.CreateSession(ctx, db.CreateSessionParams{
		AccountID: me.Account.ID, TokenHash: secretbox.Hash(secretbox.NewToken(accounts.SessionPrefix)), Client: accounts.ClientCLI, ClientName: "forge-pages CLI v0.5.0",
		CreatedAt: now - 3600, LastUsedAt: now - 600, ExpiresAt: now + 1800,
	}); err != nil {
		t.Fatal(err)
	}
	return e, alice
}

// varietyFiles is what docs serves: a folder with more than one page of files, and for the file viewer
// an image, binary data, more text than it shows, an awkward name, and scripts that must never run.
func varietyFiles() site {
	files := site{
		"index.html":                        "<!doctype html><title>second</title><script>top.hacked = true</script><h1>second</h1>",
		"assets/pixel.png":                  "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\xdac\xfc\xcf\xc0P\x0f\x00\x04\x85\x01\x80\x84\xa9\x8c!\x00\x00\x00\x00IEND\xaeB`\x82",
		"assets/logo.svg":                   `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="80" onload="top.hacked = true"><script>top.hacked = true</script><rect width="80" height="80" fill="#fc5d34"/></svg>`,
		"assets/data.bin":                   "\x00\x01\x02",
		"assets/bundle.js":                  strings.Repeat("console.log('forge-pages');\n", 50_000),
		"notes/50% done; q&a #1 + more.txt": "awkward",
		"notes/a-rather-long-name-that-has-to-wrap-on-a-narrow-screen-because-it-does-not-fit-0123456789abcdef.txt": "",
	}
	for n := range 30 {
		files[fmt.Sprintf("guides/chapter-%02d.html", n+1)] = "chapter"
	}
	return files
}

// TestVarietyFixture keeps the Playwright variety fixture working: everything its documentation
// promises is reachable through the API.
func TestVarietyFixture(t *testing.T) {
	e, alice := varietySetup(t)

	var info apitypes.ServerInfo
	e.must(e.call(http.MethodGet, apitypes.ServerPath, alice, nil, &info))
	if !info.ManagedTLS || !info.WebEnabled {
		t.Fatalf("server info %+v", info)
	}
	type page[T any] struct {
		Items []T
		Total int
	}
	var ps page[apitypes.Project]
	e.must(e.call(http.MethodGet, "/api/v1/projects?page_size=100", alice, nil, &ps))
	if want := 3 + varietyDemoProjects + 2; ps.Total != want {
		t.Fatalf("alice sees %d projects, want %d", ps.Total, want)
	}
	// A namespace filter includes nested groups; one certificate is found by its exact name.
	for ns, want := range map[string]int{"gitlab.example/acme": 2, "gitlab.example/acme/web%20team/ops": 1, "gitlab.example/ac": 0} {
		var nested page[apitypes.Project]
		e.must(e.call(http.MethodGet, "/api/v1/projects?namespace="+ns, alice, nil, &nested))
		if nested.Total != want {
			t.Errorf("%d projects in %s, want %d", nested.Total, ns, want)
		}
	}
	var cert page[apitypes.TLSStatus]
	e.must(e.call(http.MethodGet, apitypes.TLSPath+"?hostname=docs.example.org", alice, nil, &cert))
	if cert.Total != 1 || cert.Items[0].Hostname != "docs.example.org" {
		t.Fatalf("certificate %+v", cert)
	}
	if info.DefaultAccess != (apitypes.DefaultAccess{Production: apitypes.AccessPublic, Previews: apitypes.AccessPublic}) {
		t.Fatalf("default access %+v", info.DefaultAccess)
	}
	forges := map[string]bool{}
	for _, p := range ps.Items {
		forges[p.Forge] = true
	}
	if !forges["fakeforge"] || !forges["gitlab.example"] {
		t.Fatalf("forges %v", forges)
	}
	var docsProject apitypes.Project
	e.must(e.call(http.MethodGet, "/api/v1/projects/docs", alice, nil, &docsProject))
	if docsProject.ProductionAccess == nil || docsProject.ProductionAccess.Configured != apitypes.AccessPassword ||
		docsProject.PreviewTLS == nil || docsProject.PreviewTLS.State != apitypes.TLSFailed {
		t.Fatalf("docs %+v", docsProject)
	}
	// carol's read grant doesn't matter: owning acme makes her an admin of docs. dave only reads it.
	for who, want := range map[string]string{"bob": "write", "carol": "admin", "dave": "read"} {
		var p apitypes.Project
		e.must(e.call(http.MethodGet, "/api/v1/projects/docs", e.mustLogin(who, ""), nil, &p))
		if p.Permission != want {
			t.Errorf("%s has %s on docs, want %s", who, p.Permission, want)
		}
	}

	var pvs []apitypes.Preview
	e.must(e.call(http.MethodGet, "/api/v1/projects/docs/previews", alice, nil, &pvs))
	numbers := []int64{}
	for _, pv := range pvs {
		numbers = append(numbers, pv.Number)
	}
	if !slices.Equal(numbers, []int64{3, 4, 7}) || pvs[2].URL != "" {
		t.Fatalf("previews %+v", pvs)
	}

	var ns page[apitypes.Namespace]
	e.must(e.call(http.MethodGet, apitypes.NamespacesPath+"?page_size=100", alice, nil, &ns))
	counts := map[string]int{}
	for _, n := range ns.Items {
		counts[n.Namespace] = n.MemberCount
	}
	for name, want := range map[string]int{
		"fakeforge/acme": 2, "fakeforge/globex": 2, "fakeforge/initech": 0,
		"gitlab.example/acme": 0, "gitlab.example/acme/web team": 0, "gitlab.example/acme/web team/ops": 0,
	} {
		if got, ok := counts[name]; !ok || got != want {
			t.Errorf("%s has %d members (listed %v), want %d", name, got, ok, want)
		}
	}
	var nested apitypes.Namespace
	e.must(e.call(http.MethodGet, namespacePath("gitlab.example/acme/web team/ops", false), alice, nil, &nested))
	var members []apitypes.NamespaceMember
	e.must(e.call(http.MethodGet, "/api/v1/memberships?namespace=fakeforge/globex", alice, nil, &members))
	statuses := map[string]string{}
	for _, m := range members {
		statuses[m.Identity] = m.Status
	}
	if statuses["fakeforge/carol"] != apitypes.MemberOwner || statuses["fakeforge/dave"] != apitypes.MemberNotOwner {
		t.Fatalf("globex members %+v", members)
	}

	var certs []apitypes.TLSStatus
	e.must(e.call(http.MethodGet, apitypes.TLSPath, alice, nil, &certs))
	if len(certs) != 4 || !slices.ContainsFunc(certs, func(c apitypes.TLSStatus) bool { return c.State == apitypes.TLSFailed && c.Project == "docs" }) {
		t.Fatalf("certificates %+v", certs)
	}
	var invites page[apitypes.Invite]
	e.must(e.call(http.MethodGet, apitypes.InvitesPath+"?page_size=100", alice, nil, &invites))
	if invites.Total != 3+varietyInvites {
		t.Fatalf("%d invites", invites.Total)
	}
	// Filtering must happen before the page limit, including when search is also set.
	e.must(e.call(http.MethodGet, apitypes.InvitesPath+"?status=redeemed&page_size=1&page=2&q=alice", alice, nil, &invites))
	if invites.Total != 3 || len(invites.Items) != 1 || invites.Items[0].Status != apitypes.InviteRedeemed {
		t.Fatalf("unexpected redeemed invite page %+v", invites)
	}
	if err := e.call(http.MethodGet, apitypes.InvitesPath+"?status=unknown", alice, nil, nil); err == nil {
		t.Fatal("accepted an unknown invite status")
	}
	var sessions []wire.Session
	e.must(e.call(http.MethodGet, "/api/v1/me/sessions", alice, nil, &sessions))
	if !slices.ContainsFunc(sessions, func(s wire.Session) bool { return s.ExpiresAt.Sub(e.clock.Now()) < time.Hour }) {
		t.Fatalf("no session expires soon: %+v", sessions)
	}

	// The site still serves alongside the rerouted API, and an admin can remove one of two members.
	if code, _ := e.body("spa."+e.cfg.BaseDomain, "/"); code != http.StatusUnauthorized && code != http.StatusFound && code != http.StatusSeeOther {
		t.Fatalf("private spa answered %d", code)
	}
	var change apitypes.MembershipChange
	e.must(e.call(http.MethodDelete, membershipPath("fakeforge/acme")+"?identity=fakeforge/carol", alice, nil, &change))
	if change.Members != 1 {
		t.Fatalf("after removing carol: %+v", change)
	}
}
