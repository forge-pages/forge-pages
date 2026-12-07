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
	var st struct{ Domain apitypes.Domain }
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if st.Domain.Verified || st.Domain.TXTValue == "" {
		t.Fatalf("claim with only a CNAME: %+v", st.Domain)
	}
	challenge := st.Domain.TXTValue
	e.dns.mu.Lock()
	e.dns.txt[st.Domain.TXTRecord] = []string{challenge}
	e.dns.mu.Unlock()
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
	if !st.Domain.Verified {
		t.Fatal("domain not verified")
	}
	if code, body := e.body("docs.example.org", "/"); code != 200 || body != "docs" {
		t.Fatalf("custom domain: %d %q", code, body)
	}
	if code, body := e.body("DOCS.example.org.", "/"); code != 200 || body != "docs" {
		t.Fatalf("host normalisation: %d %q", code, body)
	}
	for _, d := range []string{"docs.example.org", docs, "pr-3." + docs} {
		if c := tlsAsk(d); c != 200 && d != "pr-3."+docs {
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
	if st.Domain.Verified || st.Domain.TXTValue == challenge {
		t.Fatalf("reattached domain reused its old verification: %+v", st.Domain)
	}
	e.dns.mu.Lock()
	e.dns.txt[st.Domain.TXTRecord] = []string{st.Domain.TXTValue}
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
	if _, err := e.srv.Store.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: "new.example.org", Challenge: "replacement-claim"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Domains.Check(ctx, p, old); err == nil {
		t.Fatal("an obsolete check should be rejected")
	} else if apiErr, ok := apierr.As(err); !ok || apiErr.Code != "domain_claim_changed" {
		t.Fatal(err)
	}
	if cur, err := e.srv.Store.GetProjectDomain(ctx, p.ID); err != nil || cur.Verified != 0 || cur.FailingSince != nil {
		t.Fatalf("replacement claim was updated: %+v, %v", cur, err)
	}
}
