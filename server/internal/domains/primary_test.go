package domains

import (
	"context"
	"log/slog"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// fakeTLS has a certificate for the names in ready and counts the change signals.
type fakeTLS struct {
	mu      sync.Mutex
	ready   map[string]bool
	signals int
	// onChange runs on every signal, e.g. to check what is committed by then.
	onChange func()
}

func (f *fakeTLS) Ready(domain string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready[domain]
}

func (f *fakeTLS) Changed() {
	f.mu.Lock()
	f.signals++
	f.mu.Unlock()
	if f.onChange != nil {
		f.onChange()
	}
}

func (f *fakeTLS) set(domain string, ready bool) {
	f.mu.Lock()
	f.ready[domain] = ready
	f.mu.Unlock()
}

// took returns the number of signals since the last call.
func (f *fakeTLS) took() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.signals
	f.signals = 0
	return n
}

// claimDNS verifies every claim in the store, except for the domains in broken.
type claimDNS struct {
	st     *store.Store
	broken map[string]bool
}

func (r *claimDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	ds, err := r.st.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range ds {
		if "_forge-pages."+d.Domain == name && !r.broken[d.Domain] {
			out = append(out, d.Challenge)
		}
	}
	return out, nil
}

func (r *claimDNS) LookupCNAME(context.Context, string) (string, error) { return "", nil }

func (r *claimDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}, nil
}

type domainEnv struct {
	*testing.T
	s   *Service
	tls *fakeTLS
	dns *claimDNS
	p   db.Project
	dir string
	now time.Time
}

func newDomainEnv(t *testing.T) *domainEnv {
	t.Helper()
	e := &domainEnv{T: t, tls: &fakeTLS{ready: map[string]bool{}}, dir: t.TempDir(), now: time.Unix(1_800_000_000, 0)}
	cfg := config.Defaults()
	cfg.BaseDomain = "pages.test"
	cfg.Domains.ServerAddresses = []string{"203.0.113.10"}
	e.s = &Service{Cfg: cfg, TLS: e.tls, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return e.now }}
	e.dns = &claimDNS{broken: map[string]bool{}}
	e.s.Resolver = e.dns
	e.open()
	e.p = e.project("docs")
	return e
}

// open opens the database, as on a restart of the server.
func (e *domainEnv) open() {
	e.Helper()
	if e.s.Store != nil {
		_ = e.s.Store.Close()
	}
	st, err := store.Open(context.Background(), e.dir)
	if err != nil {
		e.Fatal(err)
	}
	e.Cleanup(func() { _ = st.Close() })
	e.s.Store, e.dns.st = st, st
}

func (e *domainEnv) project(name string) db.Project {
	e.Helper()
	p, err := e.s.Store.CreateProject(e.Context(), db.CreateProjectParams{Forge: "fakeforge", ForgeRepoID: name, RepoPath: "acme/" + name, Name: name})
	if err != nil {
		e.Fatal(err)
	}
	return p
}

func (e *domainEnv) apply(domains ...string) []string {
	e.Helper()
	notes, err := e.s.Apply(e.Context(), e.p, domains, nil)
	if err != nil {
		e.Fatal(err)
	}
	return notes
}

// wantPrimary checks the active primary through both lookups and the API flag. want is empty for none.
func (e *domainEnv) wantPrimary(want string) {
	e.Helper()
	d, ok, err := e.s.ActivePrimary(e.Context(), e.p.ID)
	if err != nil || ok != (want != "") || d.Domain != want {
		e.Fatalf("active primary = %q (%v, %v), want %q", d.Domain, ok, err, want)
	}
	claims, err := e.s.Store.ListProjectDomains(e.Context(), e.p.ID)
	if err != nil {
		e.Fatal(err)
	}
	if d, ok := e.s.Primary(e.Context(), claims); ok != (want != "") || d.Domain != want {
		e.Fatalf("primary of the claims = %q (%v), want %q", d.Domain, ok, want)
	}
	flagged := want
	if want == "" { // the configured primary, if it was claimed
		for _, d := range claims {
			if d.Position == 0 {
				flagged = d.Domain
			}
		}
	}
	for _, st := range e.s.Statuses(e.Context(), e.p, claims) {
		if st.Primary != (st.Domain == flagged) {
			e.Errorf("status of %s: primary = %v, want %q to be it", st.Domain, st.Primary, flagged)
		}
	}
}

func TestPrimaryNeedsACertificate(t *testing.T) {
	e := newDomainEnv(t)
	notes := e.apply("a.example", "www.a.example")
	if !slices.Contains(notes, "custom domain a.example is verified; it serves once its TLS certificate is issued") {
		t.Errorf("notes: %q", notes)
	}
	e.wantPrimary("")

	// A ready alias is never promoted.
	e.tls.set("www.a.example", true)
	e.wantPrimary("")

	e.tls.set("a.example", true)
	e.wantPrimary("a.example")
	if notes := e.apply("a.example", "www.a.example"); !slices.Contains(notes, "custom domain a.example is verified") {
		t.Errorf("notes: %q", notes)
	}

	// Expiry and recovery.
	e.tls.set("a.example", false)
	e.wantPrimary("")
	e.tls.set("a.example", true)
	e.wantPrimary("a.example")
}

func TestWithoutManagedTLSVerificationIsEnough(t *testing.T) {
	e := newDomainEnv(t)
	e.s.TLS = nil
	e.dns.broken["a.example"] = true
	e.apply("a.example", "b.example")
	e.wantPrimary("")
	e.dns.broken["a.example"] = false
	e.s.RecheckAll(t.Context())
	e.wantPrimary("a.example")
}

func TestReorderRetainsTheReadyPrimary(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.tls.set("c.example", true)
	e.apply("a.example", "b.example", "c.example")
	e.wantPrimary("a.example")

	e.apply("b.example", "c.example", "a.example")
	e.wantPrimary("a.example")

	// It survives a restart and further deploys, also of another order, and a lapse of its certificate.
	e.open()
	e.wantPrimary("a.example")
	e.apply("b.example", "a.example", "c.example")
	e.wantPrimary("a.example")
	e.tls.set("a.example", false)
	e.wantPrimary("")
	e.apply("b.example", "a.example", "c.example")
	e.wantPrimary("")
	e.tls.set("a.example", true)
	e.wantPrimary("a.example")

	// Once the new primary was ready, the old one is an ordinary alias.
	e.tls.set("b.example", true)
	e.wantPrimary("b.example")
	e.tls.set("b.example", false)
	e.wantPrimary("")
	e.open()
	e.wantPrimary("")
}

func TestReorderWithoutAReadyPrimaryRetainsNone(t *testing.T) {
	e := newDomainEnv(t)
	e.apply("a.example", "b.example")
	e.apply("b.example", "a.example")
	e.tls.set("a.example", true)
	e.wantPrimary("")
	e.tls.set("b.example", true)
	e.wantPrimary("b.example")
}

func TestOmittedPrimaryIsReleasedImmediately(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.tls.set("c.example", true)
	e.apply("a.example", "c.example")
	e.wantPrimary("a.example")
	e.apply("b.example", "c.example")
	e.wantPrimary("")
	if _, err := e.s.Store.GetVerifiedDomain(t.Context(), "a.example"); !store.IsNotFound(err) {
		t.Fatalf("a.example is still claimed: %v", err)
	}

	// Listing it again is a new claim and not the former primary.
	e.apply("b.example", "a.example")
	e.wantPrimary("")

	// Releasing a retained primary.
	e.tls.set("b.example", true)
	e.wantPrimary("b.example")
	e.apply("d.example", "b.example")
	e.wantPrimary("b.example")
	e.apply("d.example", "c.example")
	e.wantPrimary("")
}

func TestRetainedPrimaryReturnsToTheFront(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example", "b.example")
	e.apply("b.example", "a.example")
	e.apply("a.example", "b.example")
	e.wantPrimary("a.example")
	e.tls.set("a.example", false)
	e.tls.set("b.example", true)
	e.wantPrimary("")
}

func TestRecheckRecordsAFinishedTransition(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example", "b.example")
	e.apply("b.example", "a.example")
	e.tls.set("b.example", true)
	e.s.RecheckAll(t.Context()) // nobody asked for the primary in between
	e.tls.set("b.example", false)
	e.wantPrimary("")
}

func TestUnverifiedReplacementKeepsTheRetainedPrimary(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example")
	// A certificate under that name doesn't make an unverified claim ready.
	e.dns.broken["b.example"] = true
	e.tls.set("b.example", true)
	e.apply("b.example", "a.example")
	e.wantPrimary("a.example")
	e.dns.broken["b.example"] = false
	e.s.RecheckAll(t.Context())
	e.wantPrimary("b.example")
}

func TestGracePeriodKeepsAReadyDomain(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example", "b.example")
	e.tls.took()

	e.dns.broken["a.example"] = true
	e.s.RecheckAll(t.Context())
	e.wantPrimary("a.example")
	if n := e.tls.took(); n != 0 {
		t.Errorf("%d change signals for a failing check within the grace period", n)
	}

	e.now = e.now.Add(e.s.Cfg.Domains.DetachAfter.D() + time.Second)
	e.s.RecheckAll(t.Context())
	e.wantPrimary("")
	if e.tls.took() == 0 {
		t.Error("detaching a domain didn't signal a change")
	}
	cleanups, err := e.s.Store.ListCleanups(t.Context())
	if err != nil || len(cleanups) != 1 || cleanups[0].Name != "a.example" {
		t.Errorf("cleanups after detaching: %+v, %v", cleanups, err)
	}
}

func TestChangedClaimsAreSignalledAfterCommit(t *testing.T) {
	e := newDomainEnv(t)
	var committed []string
	e.tls.onChange = func() { // reads through another connection, so it only sees committed claims
		committed = nil
		ds, err := e.s.Store.ListDomains(context.Background())
		if err != nil {
			t.Error(err)
		}
		for _, d := range ds {
			if d.Verified == 1 {
				committed = append(committed, d.Domain)
			}
		}
	}
	want := func(step string, domains ...string) {
		t.Helper()
		if e.tls.took() == 0 || !slices.Equal(committed, domains) {
			t.Fatalf("%s: verified claims at the last signal: %q, want %q", step, committed, domains)
		}
	}

	e.dns.broken["b.example"] = true
	e.apply("a.example", "b.example")
	want("verified on deploy", "a.example")

	e.apply("a.example", "b.example")
	if n := e.tls.took(); n != 0 {
		t.Fatalf("%d signals without a change", n)
	}

	e.dns.broken["b.example"] = false
	if _, err := e.s.Recheck(t.Context(), e.p, "b.example"); err != nil {
		t.Fatal(err)
	}
	want("verified on recheck", "a.example", "b.example")

	e.apply("b.example")
	want("removed", "b.example")
	e.apply()
	want("all removed")
}

func TestRecheckOfOneDomainReportsTheActivePrimary(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example", "b.example")
	e.apply("b.example", "a.example")
	for domain, primary := range map[string]bool{"a.example": true, "b.example": false} {
		sts, err := e.s.Recheck(t.Context(), e.p, domain)
		if err != nil || len(sts) != 1 || sts[0].Domain != domain || sts[0].Primary != primary {
			t.Errorf("recheck %s: %+v, %v; want primary = %v", domain, sts, err, primary)
		}
	}
}

// A check that started before a domain changed hands must not bring the old claim back.
func TestReassignmentDuringVerification(t *testing.T) {
	e := newDomainEnv(t)
	e.tls.set("a.example", true)
	e.apply("a.example")
	old, err := e.s.Store.GetVerifiedDomain(t.Context(), "a.example")
	if err != nil {
		t.Fatal(err)
	}
	e.apply()
	first := e.p
	e.p = e.project("blog")
	e.apply("a.example")
	e.wantPrimary("a.example")

	e.tls.took()
	if _, err := e.s.Check(t.Context(), first, old); err == nil {
		t.Error("the released claim passed a check")
	}
	if n := e.tls.took(); n != 0 {
		t.Errorf("%d signals for a released claim", n)
	}
	if d, err := e.s.Store.GetVerifiedDomain(t.Context(), "a.example"); err != nil || d.ProjectID != e.p.ID {
		t.Errorf("owner = %+v, %v, want blog", d, err)
	}
	// A certificate that is still loaded doesn't help the previous owner.
	e.p = first
	e.apply("a.example")
	e.wantPrimary("")
}
