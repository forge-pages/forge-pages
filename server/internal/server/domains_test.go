package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestCustomDomains(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	cfg := repoconfig.Repo{Domain: "docs.example.org"}

	// Without DNS, the domain is pending and doesn't serve.
	res := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "docs"})
	if len(res.Warnings) == 0 {
		t.Fatalf("expected a DNS warning, got %+v", res)
	}
	if code, _ := e.body("docs.example.org", "/"); code != 404 {
		t.Fatalf("unverified domain serves: %d", code)
	}
	tlsAsk := func(domain string) int {
		rec := httptest.NewRecorder()
		e.srv.Internal.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tls/ask?domain="+domain, nil))
		return rec.Code
	}
	if c := tlsAsk("docs.example.org"); c == 200 {
		t.Fatal("tls ask approved an unverified domain")
	}

	// The CNAME routes the site but the claim still needs its own TXT challenge.
	e.dns.setCNAME("docs.example.org", docs)
	var st apitypes.DomainStatus
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if st.Domains[0].Verified || st.Domains[0].TXTValue == "" {
		t.Fatalf("claim with only a CNAME: %+v", st.Domains)
	}
	challenge := st.Domains[0].TXTValue
	e.dns.mu.Lock()
	e.dns.txt[st.Domains[0].TXTRecord] = []string{challenge}
	e.dns.mu.Unlock()
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if !st.Domains[0].Verified {
		t.Fatal("domain not verified")
	}
	if code, body := e.body("docs.example.org", "/"); code != 200 || body != "docs" {
		t.Fatalf("custom domain: %d %q", code, body)
	}
	if code, body := e.body("DOCS.example.org.", "/"); code != 200 || body != "docs" {
		t.Fatalf("host normalisation: %d %q", code, body)
	}
	for _, d := range []string{"docs.example.org", docs, "pr-3--" + docs} {
		if c := tlsAsk(d); c != 200 && d != "pr-3--"+docs {
			t.Fatalf("tls ask %s = %d", d, c)
		}
	}
	if c := tlsAsk("evil.example.org"); c == 200 {
		t.Fatal("tls ask approved an unknown domain")
	}
	if c := tlsAsk("nope.pages.test"); c == 200 {
		t.Fatal("tls ask approved an unknown project")
	}

	// Another project can't claim a verified domain.
	e.enable(alice, "fakeforge/alice")
	res = e.mustDeploy(e.mint("alice/blog", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "blog"})
	if !strings.Contains(strings.Join(res.Warnings, " "), "already verified by another project") {
		t.Fatalf("expected a conflict warning, got %+v", res.Warnings)
	}
	if _, body := e.body("docs.example.org", "/"); body != "docs" {
		t.Fatalf("second project took over the domain: %q", body)
	}

	// DNS removed: detached after detach_after.
	e.dns.clear("docs.example.org")
	ctx := context.Background()
	e.srv.Domains.RecheckAll(ctx)
	if code, _ := e.body("docs.example.org", "/"); code != 200 {
		t.Fatalf("domain detached too early: %d", code)
	}
	e.clock.Advance(3 * 24 * time.Hour)
	e.srv.Domains.RecheckAll(ctx)
	if code, _ := e.body("docs.example.org", "/"); code != 404 {
		t.Fatalf("domain still serves after detach: %d", code)
	}

	// TXT + A records also verify, but the prior claim's challenge cannot be reused.
	e.dns.mu.Lock()
	e.dns.txt["_forge-pages.docs.example.org"] = []string{challenge}
	e.dns.ips["docs.example.org"] = []string{"203.0.113.10"}
	e.dns.mu.Unlock()
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: cfg}, site{"index.html": "docs"})
	e.must(e.call("GET", "/api/v1/projects/docs/domain", alice, nil, &st))
	if st.Domains[0].Verified || st.Domains[0].TXTValue == challenge {
		t.Fatalf("reattached domain reused its old verification: %+v", st.Domains)
	}
	e.dns.mu.Lock()
	e.dns.txt[st.Domains[0].TXTRecord] = []string{st.Domains[0].TXTValue}
	e.dns.mu.Unlock()
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if code, _ := e.body("docs.example.org", "/"); code != 200 {
		t.Fatalf("TXT verification: %d", code)
	}
}

func TestDomainCheckDoesNotUpdateReplacementClaim(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	p, err := e.srv.Store.CreateProject(ctx, db.CreateProjectParams{Forge: "fakeforge", ForgeRepoID: "42", Name: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := e.srv.Store.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "docs.example.org", Challenge: "first-claim"})
	if err != nil {
		t.Fatal(err)
	}
	e.dns.setCNAME(old.Domain, "docs.pages.test")
	e.dns.mu.Lock()
	e.dns.txt["_forge-pages."+old.Domain] = []string{old.Challenge}
	e.dns.mu.Unlock()
	// The domain is released and claimed again, with a new challenge.
	if err := e.srv.Store.ReleaseDomain(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Store.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: old.Domain, Challenge: "replacement-claim"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Domains.Check(ctx, p, old); err == nil {
		t.Fatal("an obsolete check should be rejected")
	} else if apiErr, ok := apierr.As(err); !ok || apiErr.Code != "domain_claim_changed" {
		t.Fatal(err)
	}
	if cur, err := e.srv.Store.ListProjectDomains(ctx, p.ID); err != nil || len(cur) != 1 || cur[0].Verified != 0 || cur[0].FailingSince != nil {
		t.Fatalf("replacement claim was updated: %+v, %v", cur, err)
	}
}

// multiDomainEnv is a server with acme/docs deployable by alice, for ADR-0010's domain lists.
type multiDomainEnv struct {
	*env
	alice string
}

func newMultiDomainEnv(t *testing.T, extraYAML string) *multiDomainEnv {
	e := newEnv(t, extraYAML)
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	return &multiDomainEnv{env: e, alice: alice}
}

// deployDomains deploys acme/docs production with the given domain list.
func (m *multiDomainEnv) deployDomains(domains ...string) *apitypes.DeployResult {
	m.t.Helper()
	return m.mustDeploy(m.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domains: domains}}, site{"index.html": "docs"})
}

// domains returns the project's domains, by name, in the order of the repo config.
func (m *multiDomainEnv) domains() []apitypes.Domain {
	m.t.Helper()
	var st apitypes.DomainStatus
	m.must(m.call("GET", "/api/v1/projects/docs/domain", m.alice, nil, &st))
	return st.Domains
}

// verify publishes a domain's TXT and CNAME records and rechecks the project.
func (m *multiDomainEnv) verify(domain string) {
	m.t.Helper()
	for _, d := range m.domains() {
		if d.Domain == domain {
			m.dns.setTXT(d.TXTRecord, d.TXTValue)
			m.dns.setCNAME(domain, docs)
		}
	}
	m.must(m.call("POST", "/api/v1/projects/docs/domain/recheck", m.alice, nil, nil))
}

func TestMultipleDomainsAreSeparateClaims(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com", "www.project.com", "project.dev")

	ds := m.domains()
	if len(ds) != 3 {
		t.Fatalf("want 3 domains, got %+v", ds)
	}
	values := map[string]bool{}
	for i, want := range []string{"project.com", "www.project.com", "project.dev"} {
		d := ds[i]
		if d.Domain != want || d.Primary != (i == 0) || d.Verified {
			t.Errorf("domains[%d] = %+v, want %s (primary: %v), unverified", i, d, want, i == 0)
		}
		if d.TXTRecord != "_forge-pages."+want || d.TXTValue == "" || values[d.TXTValue] {
			t.Errorf("domains[%d] needs its own TXT challenge: %+v", i, d)
		}
		values[d.TXTValue] = true
	}
}

func TestNonPrimaryDomainsRedirectToVerifiedPrimary(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com", "www.project.com")

	// Until the primary is verified, www serves the site itself.
	m.verify("www.project.com")
	if code, body := m.body("www.project.com", "/"); code != 200 || body != "docs" {
		t.Fatalf("www before the primary is verified: %d %q", code, body)
	}
	if code, _ := m.body("project.com", "/"); code != 404 {
		t.Fatalf("unverified primary serves: %d", code)
	}

	m.verify("project.com")
	resp := m.get("www.project.com", "/guide/?x=1")
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || loc != "http://project.com/guide/?x=1" {
		t.Fatalf("www after the primary is verified: %d %q", resp.StatusCode, loc)
	}
	if code, body := m.body("project.com", "/"); code != 200 || body != "docs" {
		t.Fatalf("primary: %d %q", code, body)
	}
	for _, d := range []string{"project.com", "www.project.com"} {
		rec := httptest.NewRecorder()
		m.srv.Internal.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tls/ask?domain="+d, nil))
		if rec.Code != 200 {
			t.Errorf("tls ask %s = %d", d, rec.Code)
		}
	}
}

func TestVerifiedPrimaryDomainIsTheProductionURL(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	projectURL := func() string {
		var p apitypes.Project
		m.must(m.call("GET", "/api/v1/projects/docs", m.alice, nil, &p))
		return p.URL
	}

	res := m.deployDomains("project.com", "www.project.com")
	if res.URL != m.siteURL(docs) || projectURL() != m.siteURL(docs) {
		t.Fatalf("before verification: deploy %q, project %q; want the base-domain host", res.URL, projectURL())
	}
	m.verify("www.project.com")
	if got := projectURL(); got != m.siteURL(docs) {
		t.Fatalf("with only www verified: %q; want the base-domain host", got)
	}

	m.verify("project.com")
	if got := projectURL(); got != "http://project.com" {
		t.Fatalf("project URL: %q", got)
	}
	if res := m.deployDomains("project.com", "www.project.com"); res.URL != "http://project.com" {
		t.Fatalf("deploy URL: %q", res.URL)
	}
}

func TestDomainListChangesKeepExistingClaims(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com", "www.project.com", "project.dev")
	txt := map[string]string{}
	for _, d := range m.domains() {
		txt[d.Domain] = d.TXTValue
	}

	// Reordering moves the primary without claiming anything again; unlisted domains are released.
	res := m.deployDomains("project.dev", "project.com")
	if !strings.Contains(strings.Join(res.Warnings, " "), "custom domain www.project.com removed") {
		t.Fatalf("expected a removal note, got %q", res.Warnings)
	}
	ds := m.domains()
	if len(ds) != 2 || ds[0].Domain != "project.dev" || !ds[0].Primary || ds[1].Domain != "project.com" || ds[1].Primary {
		t.Fatalf("after reordering: %+v", ds)
	}
	for _, d := range ds {
		if d.TXTValue != txt[d.Domain] {
			t.Errorf("%s got a new TXT value", d.Domain)
		}
	}

	// Recheck one domain only.
	var st apitypes.DomainStatus
	m.must(m.call("POST", "/api/v1/projects/docs/domain/recheck", m.alice, apitypes.DomainRecheckRequest{Domain: "project.com"}, &st))
	if len(st.Domains) != 1 || st.Domains[0].Domain != "project.com" {
		t.Fatalf("recheck of one domain: %+v", st.Domains)
	}
	if err := m.call("POST", "/api/v1/projects/docs/domain/recheck", m.alice, apitypes.DomainRecheckRequest{Domain: "www.project.com"}, nil); err == nil || err.Status != 404 {
		t.Fatalf("recheck of a released domain: %v", err)
	}
}

func TestUnclaimableDomainsDontBlockTheRest(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	// alice/blog owns project.com.
	m.enable(m.alice, "fakeforge/alice")
	m.mustDeploy(m.mint("alice/blog", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domains: []string{"project.com"}}}, site{"index.html": "blog"})
	var blog apitypes.DomainStatus
	m.must(m.call("GET", "/api/v1/projects/blog/domain", m.alice, nil, &blog))
	m.dns.setTXT(blog.Domains[0].TXTRecord, blog.Domains[0].TXTValue)
	m.dns.setCNAME("project.com", "blog.pages.test")
	m.must(m.call("POST", "/api/v1/projects/blog/domain/recheck", m.alice, nil, nil))

	// Six domains, past the default limit of five, and the first one is taken.
	res := m.deployDomains("project.com", "www.project.com", "a.example.org", "b.example.org", "c.example.org", "d.example.org", "e.example.org")
	warnings := strings.Join(res.Warnings, "\n")
	for _, want := range []string{
		"domain project.com is already verified by another project",
		"domain e.example.org ignored: a project can have at most 5 custom domains",
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("missing warning %q in:\n%s", want, warnings)
		}
	}
	ds := m.domains()
	if len(ds) != 5 || ds[0].Domain != "www.project.com" || ds[4].Domain != "d.example.org" {
		t.Fatalf("claimed: %+v", ds)
	}
	// The primary (project.com) wasn't claimed, so no other domain is primary.
	for _, d := range ds {
		if d.Primary {
			t.Errorf("%s became primary", d.Domain)
		}
	}
	m.verify("www.project.com")
	if code, body := m.body("www.project.com", "/"); code != 200 || body != "docs" {
		t.Fatalf("www without a primary: %d %q", code, body)
	}
}

func TestDomainCommands(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com", "www.project.com")
	m.verify("www.project.com")
	vars := m.loggedInVars(m.alice)

	// status shows the last check, the records still needed, and how to check again.
	out, _, err := m.runCLI(vars, "domain", "status", "docs")
	if err != nil {
		t.Fatal(err)
	}
	primary := strings.Index(out, "docs: project.com (primary) is not verified (last checked ")
	www := strings.Index(out, "docs: www.project.com is verified (last checked ")
	if primary < 0 || www < primary ||
		!strings.Contains(out, "\n  Add the TXT record _forge-pages.project.com = \"") ||
		!strings.Contains(out, "\n  Point project.com to docs.pages.test with a CNAME, or use A record 203.0.113.10.\n") ||
		!strings.HasSuffix(out, "After changing DNS records, run `git pages domain recheck docs` to check them again.\n") {
		t.Fatalf("domain status:\n%s", out)
	}

	// With the CNAME in place, only the TXT record is still needed.
	m.dns.setCNAME("project.com", docs)
	out, _, err = m.runCLI(vars, "domain", "recheck", "docs", "project.com")
	if err != nil || !strings.Contains(out, "Add the TXT record _forge-pages.project.com") ||
		strings.Contains(out, "Point project.com") || strings.Contains(out, "last checked") || strings.Contains(out, "recheck") {
		t.Fatalf("recheck with the CNAME in place: %v\n%s", err, out)
	}

	// With the TXT record in place instead, only the routing is still needed.
	m.dns.clear("project.com")
	m.dns.setTXT("_forge-pages.project.com", m.domains()[0].TXTValue)
	out, _, err = m.runCLI(vars, "domain", "recheck", "docs", "project.com")
	if err != nil || !strings.Contains(out, "Point project.com to docs.pages.test") || strings.Contains(out, "Add the TXT record") {
		t.Fatalf("recheck with the TXT record in place: %v\n%s", err, out)
	}

	out, _, err = m.runCLI(vars, "domain", "recheck", "docs", "www.project.com")
	if err != nil || strings.TrimSpace(out) != "docs: www.project.com is verified." {
		t.Fatalf("recheck of one domain: %v\n%s", err, out)
	}
	if _, _, err = m.runCLI(vars, "domain", "recheck", "docs", "nope.example.org"); err == nil || !strings.Contains(err.Error(), "nope.example.org is not a custom domain of docs") {
		t.Fatalf("recheck of an unknown domain: %v", err)
	}

	out, _, err = m.runCLI(vars, "project", "show", "docs")
	if err != nil || !strings.Contains(out, "Custom domains:     project.com (primary, not verified), www.project.com (verified)") {
		t.Fatalf("project show: %v\n%s", err, out)
	}
}

func TestDomainStatusNamesTheRecordsStillNeeded(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	needs := func(domain string) (txt, routing bool) {
		m.t.Helper()
		var st apitypes.DomainStatus
		m.must(m.call("POST", "/api/v1/projects/docs/domain/recheck", m.alice, apitypes.DomainRecheckRequest{Domain: domain}, &st))
		return st.Domains[0].NeedsTXT, st.Domains[0].NeedsRouting
	}
	m.deployDomains("project.com")
	d := m.domains()[0]
	if !d.NeedsTXT || !d.NeedsRouting {
		t.Fatalf("without any records: %+v", d)
	}

	m.dns.setCNAME("project.com", docs)
	if txt, routing := needs("project.com"); !txt || routing {
		t.Fatalf("with only the CNAME: needs TXT %v, routing %v", txt, routing)
	}

	m.dns.clear("project.com")
	m.dns.setTXT(d.TXTRecord, d.TXTValue)
	if txt, routing := needs("project.com"); txt || !routing {
		t.Fatalf("with only the TXT record: needs TXT %v, routing %v", txt, routing)
	}
	m.dns.mu.Lock()
	m.dns.ips["project.com"] = []string{"198.51.100.7"}
	m.dns.mu.Unlock()
	if txt, routing := needs("project.com"); txt || !routing {
		t.Fatalf("with an A record elsewhere: needs TXT %v, routing %v", txt, routing)
	}

	m.dns.setCNAME("project.com", docs)
	if txt, routing := needs("project.com"); txt || routing {
		t.Fatalf("verified: needs TXT %v, routing %v", txt, routing)
	}
}

func TestDeployWarningNamesOnlyTheMissingRecords(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.dns.setCNAME("project.com", docs)
	warnings := strings.Join(m.deployDomains("project.com").Warnings, "\n")
	if !strings.Contains(warnings, "Add TXT _forge-pages.project.com = ") || strings.Contains(warnings, "CNAME") {
		t.Fatalf("with only the CNAME in place:\n%s", warnings)
	}

	m.dns.clear("project.com")
	m.dns.setTXT("_forge-pages.project.com", m.domains()[0].TXTValue)
	warnings = strings.Join(m.deployDomains("project.com").Warnings, "\n")
	if !strings.Contains(warnings, "Point project.com to docs.pages.test with a CNAME, or use A record 203.0.113.10.") || strings.Contains(warnings, "Add TXT") {
		t.Fatalf("with only the TXT record in place:\n%s", warnings)
	}
}

func TestDomainStatusListsServerAddresses(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com")
	var st apitypes.DomainStatus
	m.must(m.call("GET", "/api/v1/projects/docs/domain", m.alice, nil, &st))
	if strings.Join(st.ServerAddresses, ",") != "203.0.113.10" {
		t.Fatalf("status: server addresses %q", st.ServerAddresses)
	}
	st = apitypes.DomainStatus{}
	m.must(m.call("POST", "/api/v1/projects/docs/domain/recheck", m.alice, nil, &st))
	if strings.Join(st.ServerAddresses, ",") != "203.0.113.10" {
		t.Fatalf("recheck: server addresses %q", st.ServerAddresses)
	}
}

func TestFailingDomainStaysActiveAndReportsDNSProblems(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	m.deployDomains("project.com")
	m.verify("project.com")
	m.dns.clear("project.com")
	vars := m.loggedInVars(m.alice)
	for _, command := range []string{"recheck", "status"} {
		out, _, err := m.runCLI(vars, "domain", command, "docs")
		if err != nil || !strings.Contains(out, "active but DNS check failed") ||
			!strings.Contains(out, "Add the TXT record") || !strings.Contains(out, "Point project.com") {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
	}
	res := m.deployDomains("project.com")
	warnings := strings.Join(res.Warnings, "\n")
	if !strings.Contains(warnings, "active but DNS check failed") || !strings.Contains(warnings, "Add TXT") ||
		!strings.Contains(warnings, "Point project.com") {
		t.Fatalf("deploy warnings: %s", warnings)
	}
	if code, body := m.body("project.com", "/"); code != 200 || body != "docs" {
		t.Fatalf("during grace period: %d %q", code, body)
	}
	m.verify("project.com")
	if d := m.domains()[0]; !d.Verified || d.FailingSince != nil || d.LastError != "" {
		t.Fatalf("after recovery: %+v", d)
	}
}
