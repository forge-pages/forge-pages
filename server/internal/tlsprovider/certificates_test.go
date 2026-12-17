package tlsprovider_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
	"github.com/mholt/acmez/v3/acme"

	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider/acmetest"
)

const preview = "*.docs.example.test"

// A preview request before the certificate exists puts the wildcard's CNAME for the challenge name
// into every resolver's cache.
func poison(t *testing.T, f *fixture, name string) {
	t.Helper()
	cname, err := f.Resolver().LookupCNAME(f.ctx(), name)
	if err != nil || cname != zone+"." {
		t.Fatalf("the wildcard doesn't answer for %s: %q, %v", name, cname, err)
	}
}

func TestIssuePreviewWildcard(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	poison(t, f, "_acme-challenge.docs.example.test")
	f.issue(preview)
	f.wantCalls("retrieve",
		"create TXT _acme-challenge.docs.example.test *",
		"retrieve",
		"deleteByNameType TXT _acme-challenge.docs.example.test")

	s := f.p.Certificates.Status(preview)
	if !s.Usable || !s.Managed || s.RenewalError != "" || time.Until(s.NotAfter) < 89*day {
		t.Errorf("%+v", s)
	}
	f.wantServed("pr-1.docs.example.test", preview)
	f.wantServed("PR-1.docs.example.test", preview)
	for _, host := range []string{"docs.example.test", "a.b.docs.example.test", "pr-1.blog.example.test", ""} {
		if _, err := f.p.Certificates.GetCertificate(&tls.ClientHelloInfo{ServerName: host}); err == nil {
			t.Errorf("a certificate is served for %q", host)
		}
	}
	if o := f.Orders(); len(o) != 1 || !slices.Equal(o[0].Names, []string{preview}) {
		t.Errorf("orders: %v", o)
	}
	if len(f.seen()) != 0 {
		t.Errorf("events: %v", f.seen())
	}

	// A usable certificate isn't requested again, also after a restart.
	f.issue(preview)
	f.restart(f.options())
	if s := f.load(preview); !s.Usable || !s.Managed {
		t.Errorf("after a restart: %+v", s)
	}
	f.wantServed("pr-1.docs.example.test", preview)
	f.wantCalls()
	if len(f.Orders()) != 1 {
		t.Errorf("orders: %v", f.Orders())
	}
}

// This is why dnsSolver asks the authoritative nameservers: CertMagic's default uses the machine's
// resolvers, and the cached CNAME hides the TXT record there.
func TestRecursiveResolverHidesTheChallenge(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	const name = "_acme-challenge.docs.example.test"
	poison(t, f, name)
	if _, err := f.Resolver().LookupTXT(f.ctx(), name); err == nil {
		t.Fatal("unexpected TXT record")
	}
	challenge := acme.Challenge{
		Type: acme.ChallengeTypeDNS01, Identifier: acme.Identifier{Type: "dns", Value: "docs.example.test"},
		Token: "token", KeyAuthorization: "token.thumbprint",
	}
	for resolver, visible := range map[string]bool{f.ResolverAddr(): false, f.DNS.Addrs[0]: true} {
		s := &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
			DNSProvider: operatorDNS{f}, Resolvers: []string{resolver}, PropagationTimeout: 3 * time.Second,
		}}
		if err := s.Present(f.ctx(), challenge); err != nil {
			t.Fatal(err)
		}
		if err := s.Wait(f.ctx(), challenge); (err == nil) != visible {
			t.Errorf("through %s: %v, want visible = %t", resolver, err, visible)
		}
		_ = s.CleanUp(f.ctx(), challenge)
	}
}

// operatorDNS writes to the zone without the provider under test.
type operatorDNS struct{ f *fixture }

func (o operatorDNS) AppendRecords(_ context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	for _, r := range records {
		o.f.Porkbun.Add(strings.TrimSuffix(libdns.AbsoluteName(r.RR().Name, zone), "."), r.RR().Type, r.RR().Data)
	}
	return records, nil
}

func (operatorDNS) DeleteRecords(context.Context, string, []libdns.Record) ([]libdns.Record, error) {
	return nil, nil
}

func TestIssueWaitsForAllNameservers(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if len(f.DNS.Addrs) < 2 {
		if os.Getenv("ACME_REQUIRE") != "" {
			t.Fatal("no IPv6 on the loopback interface for a second nameserver")
		}
		t.Skip("needs IPv6 on the loopback interface for a second nameserver")
	}
	f.ensure("docs")
	const lag = 3 * time.Second
	f.DNS.Lag(f.DNS.Addrs[1], lag)
	start := time.Now()
	f.issue(preview)
	if d := time.Since(start); d < lag {
		t.Errorf("the challenge was submitted after %v, before all nameservers had the record", d)
	}
}

// A TXT record below a name without a record would hide the operator's wildcard.
func TestIssueNeedsRouting(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.Porkbun.Add("docs.example.test", "CNAME", zone)
	err := f.p.Certificates.Issue(f.ctx(), preview)
	if err == nil || !strings.Contains(err.Error(), "docs.example.test and *.docs.example.test must exist") {
		t.Errorf("got %v", err)
	}
	if w := f.Porkbun.Writes(); len(w) != 0 {
		t.Error(w)
	}
	f.ensure("docs")
	f.issue(preview)
}

// Both have the ACME identifier example.test, for which CertMagic keeps a single challenge.
//
//nolint:paralleltest // TestCustomDomains uses the identifier too, and CertMagic's challenges are global
func TestBaseAndItsWildcardTogether(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for _, name := range []string{zone, "*." + zone} {
		wg.Go(func() { f.issue(name) })
	}
	wg.Wait()
	f.wantServed(zone, zone)
	f.wantServed("docs."+zone, "*."+zone)
	f.wantCalls("retrieve", "create TXT _acme-challenge.example.test *", "retrieve", "deleteByNameType TXT _acme-challenge.example.test")
}

// Custom domains are validated over HTTP. Their DNS is never touched, not even for the parent of
// the base domain, which is in the same zone.
func TestCustomDomains(t *testing.T) {
	t.Parallel()
	f := setupBase(t, "pages.example.test")
	f.Porkbun.Add(zone, "MX", "mail.example.test")
	f.untouched = operatorRecords(f.Porkbun.Records(), f.base)
	f.DNS.AddHost("www.customer.test")
	for _, name := range []string{zone, "www.customer.test"} {
		f.issue(name)
		f.wantServed(name, name)
	}
	f.wantCalls()

	// The provider manages projects of the base domain only.
	f.ensure("docs")
	f.issue("*.docs.pages.example.test")
	f.issue("*.pages.example.test")
	for _, name := range []string{
		"*.example.test", "*.customer.test", "*.a.docs.pages.example.test", "*.docs.notpages.example.test",
		"*.docs.pages.example.test.evil.test", "*", "*.*.pages.example.test", "192.0.2.1", "", "a b.test",
	} {
		if err := f.p.Certificates.Issue(f.ctx(), name); err == nil {
			t.Errorf("%q is accepted", name)
		}
	}
	if len(f.Orders()) != 4 {
		t.Errorf("orders: %v", f.Orders())
	}
}

func TestOverlappingRequests(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { f.issue(preview) })
	}
	wg.Wait()
	if len(f.Orders()) != 1 {
		t.Errorf("orders: %v", f.Orders())
	}
	f.wantCalls("retrieve", "create TXT _acme-challenge.docs.example.test *", "retrieve", "deleteByNameType TXT _acme-challenge.docs.example.test")
}

func TestInterruptedChallenge(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.DNS.Lag(f.DNS.Addrs[0], time.Hour) // never becomes visible
	ctx, cancel := context.WithCancel(f.ctx())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.p.Certificates.Issue(ctx, preview) }()
	eventually(t, "the challenge is published", func() bool { return len(f.txt()) == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if txt := f.txt(); len(txt) != 0 {
		t.Errorf("left behind: %v", txt)
	}
	f.calls()

	// A process that was killed leaves the record behind. The next order removes it first.
	f.DNS.Lag(f.DNS.Addrs[0], 0)
	f.Porkbun.Add("_acme-challenge.docs.example.test", "TXT", "leftover")
	f.issue(preview)
	f.wantCalls("retrieve",
		"deleteByNameType TXT _acme-challenge.docs.example.test",
		"create TXT _acme-challenge.docs.example.test *",
		"retrieve",
		"deleteByNameType TXT _acme-challenge.docs.example.test")
}

func TestUnansweredChallengeCreation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.Porkbun.Fail(acmetest.Create, acmetest.Drop)
	if err := f.p.Certificates.Issue(f.ctx(), preview); err == nil {
		t.Fatal("the failure isn't reported")
	}
	if txt := f.txt(); len(txt) != 0 {
		t.Errorf("left behind: %v", txt)
	}
}

func TestFailedChallengeCleanup(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.Porkbun.Fail(acmetest.DeleteTXT, acmetest.Refuse)
	f.issue(preview) // the certificate is good nevertheless
	if len(f.txt()) != 1 || !strings.Contains(f.log.String(), "could not remove the ACME challenge record") {
		t.Errorf("records %v, log:\n%s", f.txt(), f.log)
	}
	if err := f.p.DNS.Remove(f.ctx(), "docs", true, true, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.txt()) != 0 {
		t.Error(f.txt())
	}
}

// Removing a project waits for its challenge, so the cleanup can't hit a later owner's record.
func TestRemoveWaitsForTheChallenge(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.DNS.Lag(f.DNS.Addrs[0], time.Hour)
	ctx, cancel := context.WithCancel(f.ctx())
	defer cancel()
	issued := make(chan error, 1)
	go func() { issued <- f.p.Certificates.Issue(ctx, preview) }()
	eventually(t, "the challenge is published", func() bool { return len(f.txt()) == 1 })
	short, stop := context.WithTimeout(f.ctx(), 50*time.Millisecond)
	defer stop()
	if err := f.p.DNS.Remove(short, "docs", true, true, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Remove during a challenge: %v", err)
	}
	f.p.Certificates.Release(preview)
	if err := f.p.DNS.Remove(f.ctx(), "docs", true, true, nil); err != nil {
		t.Error(err)
	}
	if err := <-issued; !errors.Is(err, tlsprovider.ErrReleased) {
		t.Errorf("Issue of a released name: %v", err)
	}
	if n := len(f.Porkbun.Records()); n != 2 {
		t.Errorf("left behind: %v", f.Porkbun.Records())
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for name, tc := range map[string]struct {
		plant  func(f *fixture)
		usable bool
	}{
		"nothing stored": {func(*fixture) {}, false},
		"valid":          {func(f *fixture) { f.plant("production", preview, now.Add(-day), now.Add(80*day)) }, true},
		"expired":        {func(f *fixture) { f.plant("production", preview, now.Add(-90*day), now.Add(-day)) }, false},
		"another name": {func(f *fixture) {
			f.plant("production", preview, now.Add(-day), now.Add(80*day), "*.blog.example.test")
		}, false},
		"broken": {func(f *fixture) {
			f.plant("production", preview, now.Add(-day), now.Add(80*day))
			dir := f.siteDir("production", preview)
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(dir)+".crt"), []byte("truncated"), 0o600); err != nil {
				f.t.Fatal(err)
			}
		}, false},
		"key of another certificate": {func(f *fixture) {
			f.plant("production", "*.blog.example.test", now.Add(-day), now.Add(80*day))
			f.plant("production", preview, now.Add(-day), now.Add(80*day))
			other, dir := f.siteDir("production", "*.blog.example.test"), f.siteDir("production", preview)
			if err := os.Rename(filepath.Join(other, filepath.Base(other)+".key"), filepath.Join(dir, filepath.Base(dir)+".key")); err != nil {
				f.t.Fatal(err)
			}
		}, false},
		"of staging": {func(f *fixture) { f.plant("staging", preview, now.Add(-day), now.Add(80*day)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.ensure("docs")
			tc.plant(f)
			s := f.load(preview)
			if s.Usable != tc.usable || s.Managed != tc.usable {
				t.Errorf("%+v", s)
			}
			_, err := f.p.Certificates.GetCertificate(&tls.ClientHelloInfo{ServerName: "pr-1.docs.example.test"})
			if (err == nil) != tc.usable {
				t.Errorf("GetCertificate: %v", err)
			}
			if f.wantCalls(); len(f.Orders()) != 0 {
				t.Errorf("loading made orders: %v", f.Orders())
			}
			f.issue(preview)
			if n := len(f.Orders()); (n == 0) != tc.usable || n > 1 {
				t.Errorf("orders: %v", f.Orders())
			}
			if !tc.usable {
				f.wantServed("pr-1.docs.example.test", preview)
			}
		})
	}
}

// Ordering another one wouldn't help: it wouldn't be valid yet either.
func TestClockBehind(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.plant("production", preview, time.Now().Add(day), time.Now().Add(90*day))
	if s := f.load(preview); s.Usable || s.Managed {
		t.Errorf("%+v", s)
	}
	if err := f.p.Certificates.Issue(f.ctx(), preview); err == nil || !strings.Contains(err.Error(), "clock") || len(f.Orders()) != 0 {
		t.Errorf("%v, orders: %v", err, f.Orders())
	}
}

func TestLoadReportsUnreadableStorage(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	f := setup(t)
	f.plant("production", preview, time.Now().Add(-day), time.Now().Add(80*day))
	dir := f.siteDir("production", preview)
	if err := os.Chmod(filepath.Join(dir, filepath.Base(dir)+".key"), 0); err != nil {
		t.Fatal(err)
	}
	if s, err := f.p.Certificates.Load(f.ctx(), preview); err == nil || s.Usable {
		t.Errorf("%+v, %v", s, err)
	}
}

func TestBackgroundRenewal(t *testing.T) {
	t.Parallel()
	f := setup(t, acmetest.Options{Validity: 12 * time.Second})
	f.restart(tlsprovider.WithRenewCheck(f.options(), 200*time.Millisecond))
	label, preview := f.renewing()
	f.issue(preview)
	first := f.p.Certificates.Status(preview)
	eventually(t, "the certificate is renewed", func() bool { return f.p.Certificates.Status(preview).NotAfter.After(first.NotAfter) })
	f.wantServed("pr-1."+label+".example.test", preview)
	e := f.seen()
	if len(e) == 0 || e[0].Kind != tlsprovider.EventRenewed || e[0].Name != preview {
		t.Errorf("events: %v", e)
	}
	if o := f.Orders(); len(o) < 2 || o[0].Replaces != "" || o[1].Replaces == "" {
		t.Errorf("a renewal has to name the certificate it replaces, which exempts it from rate limits: %v", o)
	}
	f.p.Certificates.Release(preview)
	eventually(t, "the last challenge is removed", func() bool { return len(f.txt()) == 0 })
}

func TestFailedRenewal(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.restart(tlsprovider.WithRenewCheck(f.options(), 100*time.Millisecond))
	_, preview := f.renewing()
	retryAt := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	f.RefuseOrder(http.StatusTooManyRequests, "rateLimited",
		"too many certificates (5) already issued for this exact set of identifiers, retry after "+retryAt.Format(time.DateTime)+" UTC: see https://letsencrypt.org/docs/rate-limits/")
	f.plant("production", preview, time.Now().Add(-80*day), time.Now().Add(10*day))
	if s := f.load(preview); !s.Usable || s.RenewalError != "the renewal is overdue" {
		t.Errorf("%+v", s)
	}
	eventually(t, "the renewal fails", func() bool { return len(f.seen()) > 0 })
	if e := f.seen()[0]; e.Kind != tlsprovider.EventRenewalFailed || e.Name != preview || !strings.Contains(e.Err.Error(), "too many certificates") {
		t.Errorf("%+v", e)
	}
	s := f.p.Certificates.Status(preview)
	if !s.Usable || !s.Managed || !strings.Contains(s.RenewalError, "too many certificates") || s.RenewalFailedAt.IsZero() || !s.RetryAt.Equal(retryAt) {
		t.Errorf("%+v", s)
	}

	// Nobody asks the CA again before the time it named, but the certificate is still good.
	f.issue(preview)
	err := f.p.Certificates.Renew(f.ctx(), preview)
	if at, ok := tlsprovider.RetryAt(err); !ok || !at.Equal(retryAt) {
		t.Errorf("Renew: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	if n := len(f.Orders()); n != 1 {
		t.Errorf("%d orders", n)
	}
}

func TestRenew(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	if err := f.p.Certificates.Renew(f.ctx(), preview); err == nil {
		t.Error("a certificate that isn't loaded can't be renewed")
	}
	f.plant("production", preview, time.Now().Add(-80*day), time.Now().Add(10*day))
	f.load(preview)
	f.RefuseOrder(http.StatusForbidden, "unauthorized", "try later")
	if err := f.p.Certificates.Renew(f.ctx(), preview); err == nil || !strings.Contains(err.Error(), "try later") {
		t.Errorf("got %v", err)
	}
	if !f.p.Certificates.Status(preview).Usable {
		t.Error("the old certificate is gone")
	}
	if err := f.p.Certificates.Renew(f.ctx(), preview); err != nil {
		t.Fatal(err)
	}
	if s := f.p.Certificates.Status(preview); time.Until(s.NotAfter) < 80*day || s.RenewalError != "" {
		t.Errorf("%+v", s)
	}
	f.wantServed("pr-1.docs.example.test", preview)
	n := len(f.Orders())
	if err := f.p.Certificates.Renew(f.ctx(), preview); err != nil || len(f.Orders()) != n {
		t.Errorf("a fresh certificate was renewed: %v", err)
	}
}

func TestFailedOrder(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.RefuseOrder(http.StatusTooManyRequests, "rateLimited", "too many new orders")
	err := f.p.Certificates.Issue(f.ctx(), preview)
	at, ok := tlsprovider.RetryAt(err)
	if wait := time.Until(at); !ok || wait < 59*time.Minute || wait > time.Hour {
		t.Errorf("%v: retry in %v", err, wait)
	}
	s := f.p.Certificates.Status(preview)
	if s.Managed || s.Usable || !s.RetryAt.Equal(at) {
		t.Errorf("%+v", s)
	}
	if err := f.p.Certificates.Issue(f.ctx(), preview); err == nil || len(f.Orders()) != 1 {
		t.Errorf("%v, orders: %v", err, f.Orders())
	}
	if len(f.seen()) != 0 {
		t.Errorf("events: %v", f.seen())
	}
}

func TestRelease(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.issue(preview)
	if err := f.p.Certificates.Purge(f.ctx(), preview, nil); !errors.Is(err, tlsprovider.ErrInUse) {
		t.Errorf("purging a name in use: %v", err)
	}
	f.p.Certificates.Release(preview)
	f.p.Certificates.Release(preview)
	if s := f.p.Certificates.Status(preview); s.Usable || s.Managed {
		t.Errorf("%+v", s)
	}
	if _, err := f.handshake("pr-1.docs.example.test"); err == nil {
		t.Error("a released name is still served")
	}
	// Taken again before the cleanup, it needs no new certificate.
	if s := f.load(preview); !s.Usable {
		t.Errorf("%+v", s)
	}
}

// CertMagic puts the result of a renewal into its cache even if the name was released meanwhile.
func TestReleaseDuringRenewal(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.restart(tlsprovider.WithRenewCheck(f.options(), 100*time.Millisecond))
	label, preview := f.renewing()
	f.plant("production", preview, time.Now().Add(-80*day), time.Now().Add(10*day))
	published, proceed := make(chan struct{}), make(chan struct{})
	f.Porkbun.OnCall(func(call string) {
		if strings.HasPrefix(call, "create TXT") {
			close(published)
			<-proceed
		}
	})
	f.load(preview)
	<-published
	f.p.Certificates.Release(preview)
	purged := make(chan error, 1)
	go func() { purged <- f.p.Certificates.Purge(f.ctx(), preview, nil) }()
	close(proceed)
	if err := <-purged; err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if exists(f.siteDir("production", preview)) {
		t.Error("the renewed certificate survived the purge")
	}
	if s := f.p.Certificates.Status(preview); s.Managed {
		t.Errorf("%+v", s)
	}
	if _, err := f.p.Certificates.GetCertificate(&tls.ClientHelloInfo{ServerName: "pr-1." + label + ".example.test"}); err == nil {
		t.Error("the released name is served again")
	}
	// The next owner of the name doesn't get the old certificate from memory either.
	if s := f.load(preview); s.Usable {
		t.Errorf("%+v", s)
	}
	if len(f.txt()) != 0 {
		t.Error(f.txt())
	}
}

// Without the purge, the old certificate stays on disk for the next owner of the name. The released
// one still must not come back from a renewal that was in progress.
func TestRenewalFinishesAfterRelease(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.restart(tlsprovider.WithRenewCheck(f.options(), 100*time.Millisecond))
	label, preview := f.renewing()
	f.plant("production", preview, time.Now().Add(-80*day), time.Now().Add(10*day))
	crt := filepath.Join(f.siteDir("production", preview), filepath.Base(f.siteDir("production", preview))+".json")
	planted, err := os.ReadFile(crt)
	if err != nil {
		t.Fatal(err)
	}
	published, proceed := make(chan struct{}), make(chan struct{})
	f.Porkbun.OnCall(func(call string) {
		if strings.HasPrefix(call, "create TXT") {
			close(published)
			<-proceed
		}
	})
	f.load(preview)
	<-published
	f.p.Certificates.Release(preview)
	close(proceed)
	eventually(t, "the renewed certificate is stored", func() bool {
		now, err := os.ReadFile(crt)
		return err == nil && string(now) != string(planted)
	})
	time.Sleep(300 * time.Millisecond) // CertMagic loads it
	if _, err := f.p.Certificates.GetCertificate(&tls.ClientHelloInfo{ServerName: "pr-1." + label + ".example.test"}); err == nil {
		t.Error("the released name is served again")
	}
	if len(f.seen()) != 0 {
		t.Errorf("events of a released name: %v", f.seen())
	}
	if err := os.RemoveAll(f.siteDir("production", preview)); err != nil {
		t.Fatal(err)
	}
	if s := f.load(preview); s.Usable || s.Managed {
		t.Errorf("loaded from memory: %+v", s)
	}
}

// CertMagic owns the renewal of a loaded certificate even after it expired. Issue then is an attempt
// right now.
func TestExpiryWhileLoaded(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, preview := f.renewing()
	hello := &tls.ClientHelloInfo{ServerName: "pr-1" + strings.TrimPrefix(preview, "*")}
	f.plant("production", preview, time.Now().Add(-90*day), time.Now().Add(2*time.Second))
	if s := f.load(preview); !s.Usable {
		t.Fatalf("%+v", s)
	}
	eventually(t, "the certificate expires", func() bool { return !f.p.Certificates.Status(preview).Usable })
	if s := f.p.Certificates.Status(preview); !s.Managed {
		t.Errorf("%+v", s)
	}
	if _, err := f.p.Certificates.GetCertificate(hello); err == nil {
		t.Error("an expired certificate is served")
	}
	f.issue(preview)
	if cert, err := f.p.Certificates.GetCertificate(hello); err != nil || time.Until(cert.Leaf.NotAfter) < day {
		t.Errorf("after the renewal: %v", err)
	}
}

func TestPurge(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	f.issue(preview)
	f.plant("staging", preview, time.Now().Add(-day), time.Now().Add(80*day))
	f.plant("production", "www.customer.test", time.Now().Add(-day), time.Now().Add(80*day))
	stored := func() []string {
		names, err := f.p.Certificates.Stored(f.ctx())
		if err != nil {
			t.Fatal(err)
		}
		return names
	}
	if got := stored(); !slices.Equal(got, []string{preview, "www.customer.test"}) {
		t.Errorf("stored: %v", got)
	}
	f.p.Certificates.Release(preview)
	taken := errors.New("taken")
	if err := f.p.Certificates.Purge(f.ctx(), preview, func(context.Context) error { return taken }); !errors.Is(err, taken) {
		t.Error(err)
	}
	if !exists(f.siteDir("production", preview)) {
		t.Error("purged against the guard's objection")
	}
	for range 2 { // the second time there is nothing left
		if err := f.p.Certificates.Purge(f.ctx(), preview, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := stored(); !slices.Equal(got, []string{"www.customer.test"}) {
		t.Errorf("stored: %v", got)
	}
	if accounts, _ := filepath.Glob(filepath.Join(f.dir, "production", "acme", "*", "users", "*")); len(accounts) != 1 {
		t.Errorf("accounts: %v", accounts)
	}
}

func TestEnvironmentsAreSeparate(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.ensure("docs")
	o := f.options()
	o.Staging = true
	f.restart(o)
	f.issue(preview)
	if !exists(f.siteDir("staging", preview)) || exists(f.siteDir("production", preview)) {
		t.Error("the staging certificate is in the wrong place")
	}
	f.restart(f.options())
	if s := f.load(preview); s.Usable {
		t.Errorf("a staging certificate is used in production: %+v", s)
	}
}

func TestExactNameBeforeWildcard(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.DNS.AddHost("x.docs.example.test")
	now := time.Now()
	for _, name := range []string{"x.docs.example.test", preview} {
		f.plant("production", name, now.Add(-day), now.Add(80*day))
		f.load(name)
	}
	served := func(host string) string {
		cert, err := f.p.Certificates.GetCertificate(&tls.ClientHelloInfo{ServerName: host})
		if err != nil {
			t.Fatal(err)
		}
		return cert.Leaf.DNSNames[0]
	}
	if got := served("x.docs.example.test."); got != "x.docs.example.test" {
		t.Error(got)
	}
	f.p.Certificates.Release("x.docs.example.test")
	if got := served("x.docs.example.test"); got != preview {
		t.Error(got)
	}
}

func TestHTTPChallengeHandlerPassesOthersOn(t *testing.T) {
	t.Parallel()
	f := setup(t)
	h := f.p.Certificates.HTTPChallengeHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, path := range []string{"/", "/.well-known/acme-challenge/", "/.well-known/acme-challenge/unknown"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.test"+path, nil))
		if w.Code != http.StatusTeapot {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

// A backup holds the TLS lock exclusively. A certificate issued meanwhile is stored afterwards, even
// if the caller gave up.
func TestBackupDuringIssuance(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var lock sync.RWMutex
	o := f.options()
	o.Lock = func(_ context.Context, exclusive bool) (func(), error) {
		if exclusive {
			t.Error("the provider must not take the lock exclusively")
		}
		lock.RLock()
		return lock.RUnlock, nil
	}
	f.restart(o)
	f.ensure("docs")
	ctx, cancel := context.WithCancel(f.ctx())
	defer cancel()
	var once sync.Once
	f.Porkbun.OnCall(func(call string) {
		if strings.HasPrefix(call, "deleteByNameType") { // validated, about to be finalized
			once.Do(func() { lock.Lock() })
		}
	})
	done := make(chan error, 1)
	go func() { done <- f.p.Certificates.Issue(ctx, preview) }()
	eventually(t, "the challenge is removed", func() bool {
		return slices.ContainsFunc(f.Porkbun.Calls(), func(c string) bool { return strings.HasPrefix(c, "deleteByNameType") })
	})
	select {
	case err := <-done:
		t.Fatalf("finished during the backup: %v", err)
	case <-time.After(3 * time.Second): // the CA has issued it by now
	}
	if exists(f.siteDir("production", preview)) {
		t.Error("written during the backup")
	}
	cancel()
	lock.Unlock()
	if err := <-done; err != nil {
		t.Logf("order returned after cancellation: %v", err)
	}
	f.restart(f.options())
	if s := f.load(preview); !s.Usable {
		t.Errorf("the certificate is lost: %+v", s)
	}
}

func TestCloseRemovesChallenges(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.restart(tlsprovider.WithRenewCheck(f.options(), 100*time.Millisecond))
	_, preview := f.renewing()
	f.DNS.Lag(f.DNS.Addrs[0], time.Hour)
	f.plant("production", preview, time.Now().Add(-80*day), time.Now().Add(10*day))
	f.load(preview)
	eventually(t, "the renewal publishes its challenge", func() bool { return len(f.txt()) == 1 })
	f.stop(f.p)
	if len(f.txt()) != 0 {
		t.Errorf("left behind: %v", f.txt())
	}
}

func TestInvalidOptions(t *testing.T) {
	t.Parallel()
	valid := tlsprovider.Options{
		BaseDomain: "pages.example.test", Zone: zone, Email: "operator@example.test", APIKey: "a", SecretAPIKey: "b",
		Dir: t.TempDir(), Lock: noLock, HTTPListen: ":80",
	}
	for name, change := range map[string]func(*tlsprovider.Options){
		"":                  func(*tlsprovider.Options) {},
		"lookalike zone":    func(o *tlsprovider.Options) { o.BaseDomain = "notexample.test" },
		"zone below base":   func(o *tlsprovider.Options) { o.Zone = "a.pages.example.test" },
		"unrelated zone":    func(o *tlsprovider.Options) { o.Zone = "other.test" },
		"local base":        func(o *tlsprovider.Options) { o.BaseDomain, o.Zone = "pages.localhost", "pages.localhost" },
		"no email":          func(o *tlsprovider.Options) { o.Email = "" },
		"no secret":         func(o *tlsprovider.Options) { o.SecretAPIKey = "" },
		"no directory":      func(o *tlsprovider.Options) { o.Dir = "" },
		"no port":           func(o *tlsprovider.Options) { o.HTTPListen = "127.0.0.1" },
		"port not known":    func(o *tlsprovider.Options) { o.HTTPListen = ":0" },
		"negative capacity": func(o *tlsprovider.Options) { o.MaxOrders = -1 },
	} {
		o := valid
		change(&o)
		p, err := tlsprovider.New(o)
		if (err == nil) != (name == "") {
			t.Errorf("%s: %v", name, err)
		}
		if p != nil {
			_ = p.Close(t.Context())
		}
	}
}
