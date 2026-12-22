package server_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/cli"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/api"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/projects"
)

// fakeTLS is a certificate manager with canned states.
type fakeTLS struct {
	mu      sync.Mutex
	certs   []apitypes.TLSStatus
	retried []string
	err     error
}

func (f *fakeTLS) Status(hostname string) apitypes.TLSStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.certs {
		if c.Hostname == hostname {
			return c
		}
	}
	return apitypes.TLSStatus{Hostname: hostname, State: apitypes.TLSNotRequested}
}

func (f *fakeTLS) Inventory() apitypes.TLSInventory {
	f.mu.Lock()
	defer f.mu.Unlock()
	return apitypes.TLSInventory{Certificates: slices.Clone(f.certs)}
}

func (f *fakeTLS) Retry(hostname string) (apitypes.TLSStatus, error) {
	st := f.Status(hostname)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, hostname)
	if st.State == apitypes.TLSFailed {
		st.State, st.LastError = apitypes.TLSPending, ""
	}
	return st, f.err
}

// tlsEnv is a server whose API reports tls, or nothing when tls is nil. dave administers the
// instance, alice is a member who administers acme/docs.
type tlsEnv struct {
	*env
	dave, alice string
	tls         *fakeTLS
}

func newTLSEnv(t *testing.T, managed bool) *tlsEnv {
	t.Helper()
	e := newEnv(t, "")
	te := &tlsEnv{env: e, dave: e.mustLogin("dave", "")}
	var inv struct{ Code string }
	e.must(e.call("POST", "/api/v1/invites", te.dave, map[string]any{}, &inv))
	te.alice = e.mustLogin("alice", inv.Code)
	e.enable(te.alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domains: []string{"docs.example.org", "www.example.org"}}}, site{"index.html": "docs"})

	s := e.srv
	a := &api.API{
		Cfg: e.cfg, Store: s.Store, Accounts: s.Accounts, Perms: s.Perms, Namespaces: s.Namespaces, Deploy: s.Deploy, Domains: s.Domains,
		Observer: &projects.Observer{Store: s.Store, Log: slog.New(slog.DiscardHandler), Now: e.clock.Now},
		Auth:     &auth.Authenticator{Accounts: s.Accounts, Verifier: s.Verifier, Store: s.Store, Now: e.clock.Now},
		Log:      slog.New(slog.DiscardHandler), Now: e.clock.Now,
	}
	if managed {
		te.tls = &fakeTLS{}
		a.TLS = te.tls
	}
	ts := httptest.NewServer(a.Handler())
	t.Cleanup(ts.Close)
	e.url = ts.URL
	return te
}

func TestTLSEndpointsNeedAnInstanceAdmin(t *testing.T) {
	e := newTLSEnv(t, true)
	e.tls.certs = []apitypes.TLSStatus{{Hostname: "*." + docs, State: apitypes.TLSFailed}}
	retry := apitypes.TLSRetryRequest{Hostname: "*." + docs}
	for _, tc := range []struct {
		name, token, code string
		status            int
	}{
		{"nobody", "", "unauthenticated", 401},
		{"a repo admin", e.alice, "admin_required", 403},
		{"a CI job", e.mint("acme/docs", main), "session_required", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.wantErr(e.call("GET", apitypes.TLSPath, tc.token, nil, nil), tc.status, tc.code)
			e.wantErr(e.call("POST", apitypes.TLSRetryPath, tc.token, retry, nil), tc.status, tc.code)
		})
	}
	if len(e.tls.retried) != 0 {
		t.Fatalf("retried %v", e.tls.retried)
	}
}

func TestTLSRetry(t *testing.T) {
	e := newTLSEnv(t, true)
	expires := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	e.tls.certs = []apitypes.TLSStatus{
		{Hostname: "*." + docs, State: apitypes.TLSFailed, LastError: "DNS provider unavailable", Kind: apitypes.TLSKindPreviews, Project: "docs"},
		{Hostname: "*." + e.cfg.BaseDomain, State: apitypes.TLSReady, ExpiresAt: &expires, RenewalError: "rate limited", Kind: apitypes.TLSKindServer},
	}
	var inv []apitypes.TLSStatus
	e.must(e.call("GET", apitypes.TLSPath, e.dave, nil, &inv))
	if len(inv) != 2 || inv[0].LastError == "" || inv[1].RenewalError != "rate limited" || !inv[1].ExpiresAt.Equal(expires) {
		t.Fatalf("inventory %+v", inv)
	}
	if inv[0].Kind != apitypes.TLSKindPreviews || inv[0].Project != "docs" || inv[1].Kind != apitypes.TLSKindServer || inv[1].Project != "" {
		t.Fatalf("associated resources %+v", inv)
	}
	// The kind and project can be searched and sorted on.
	var found apitypes.Page[apitypes.TLSStatus]
	e.must(e.call("GET", apitypes.TLSPath+"?q=previews&sort=project&order=desc", e.dave, nil, &found))
	if found.Total != 1 || found.Items[0].Project != "docs" {
		t.Fatalf("search by kind %+v", found)
	}

	var st apitypes.TLSStatus
	e.must(e.call("POST", apitypes.TLSRetryPath, e.dave, apitypes.TLSRetryRequest{Hostname: "*." + strings.ToUpper(docs) + "."}, &st))
	if st.Hostname != "*."+docs || st.State != apitypes.TLSPending {
		t.Fatalf("retry %+v", st)
	}
	if !slices.Equal(e.tls.retried, []string{"*." + docs}) {
		t.Fatalf("retried %v", e.tls.retried)
	}

	// Only names the server needs can be retried: a request can't create an order.
	for _, name := range []string{"pr-1." + docs, "evil.example.org", "*.nope." + e.cfg.BaseDomain} {
		e.wantErr(e.call("POST", apitypes.TLSRetryPath, e.dave, apitypes.TLSRetryRequest{Hostname: name}, nil), 404, "unknown_certificate")
	}
	e.wantErr(e.call("POST", apitypes.TLSRetryPath, e.dave, nil, nil), 400, "invalid_request")
	e.wantErr(e.call("POST", apitypes.TLSRetryPath, e.dave, map[string]any{"hostname": "x", "force": true}, nil), 400, "invalid_request")
	if len(e.tls.retried) != 1 {
		t.Fatalf("retried %v", e.tls.retried)
	}

	// The manager's own errors pass through.
	e.tls.err = apierr.BadGateway("tls_unavailable", "shutting down")
	e.wantErr(e.call("POST", apitypes.TLSRetryPath, e.dave, apitypes.TLSRetryRequest{Hostname: "*." + docs}, nil), 502, "tls_unavailable")
}

func TestProjectAndDomainTLS(t *testing.T) {
	e := newTLSEnv(t, true)
	// Both names have a certificate in the inventory, but only the verified claim is this project's.
	e.tls.certs = []apitypes.TLSStatus{
		{Hostname: "*." + e.cfg.BaseDomain, State: apitypes.TLSReady},
		{Hostname: "docs.example.org", State: apitypes.TLSFailed, LastError: "port 80 is unreachable"},
		{Hostname: "www.example.org", State: apitypes.TLSReady},
	}
	var st apitypes.DomainStatus
	e.must(e.call("GET", "/api/v1/projects/docs/domain", e.alice, nil, &st))
	e.dns.setTXT(st.Domains[0].TXTRecord, st.Domains[0].TXTValue)
	e.dns.setCNAME("docs.example.org", docs)

	check := func(what string, ds []apitypes.Domain) {
		t.Helper()
		if len(ds) != 2 || ds[0].TLS == nil || ds[1].TLS == nil {
			t.Fatalf("%s: %+v", what, ds)
		}
		if !ds[0].Verified || ds[0].TLS.State != apitypes.TLSFailed || ds[0].TLS.LastError != "port 80 is unreachable" || ds[0].LastError != "" {
			t.Errorf("%s: verified domain %+v, TLS %+v", what, ds[0], ds[0].TLS)
		}
		if ds[1].Verified || ds[1].TLS.State != apitypes.TLSNotRequested || ds[1].TLS.Hostname != "www.example.org" {
			t.Errorf("%s: unverified domain %+v, TLS %+v", what, ds[1], ds[1].TLS)
		}
	}
	st = apitypes.DomainStatus{} // decoding keeps the old values of omitted fields
	e.must(e.call("POST", "/api/v1/projects/docs/domain/recheck", e.alice, nil, &st))
	check("recheck", st.Domains)
	st = apitypes.DomainStatus{}
	e.must(e.call("GET", "/api/v1/projects/docs/domain", e.alice, nil, &st))
	check("domain status", st.Domains)
	var p apitypes.Project
	e.must(e.call("GET", "/api/v1/projects/docs", e.alice, nil, &p))
	check("project", p.Domains)

	// Right after verification, the certificate manager may not know the domain yet.
	e.tls.mu.Lock()
	e.tls.certs = e.tls.certs[:1]
	e.tls.mu.Unlock()
	st = apitypes.DomainStatus{}
	e.must(e.call("GET", "/api/v1/projects/docs/domain", e.alice, nil, &st))
	if got := st.Domains[0].TLS.State; got != apitypes.TLSPending {
		t.Errorf("a verified domain without a certificate is %q", got)
	}
	if p.ProductionTLS == nil || p.ProductionTLS.State != apitypes.TLSReady || p.ProductionTLS.Hostname != "*."+e.cfg.BaseDomain {
		t.Errorf("production TLS %+v", p.ProductionTLS)
	}
	if p.PreviewTLS == nil || p.PreviewTLS.State != apitypes.TLSNotRequested || p.PreviewTLS.Hostname != "*."+docs {
		t.Errorf("preview TLS %+v", p.PreviewTLS)
	}
}

func TestTLSOnLocalHTTP(t *testing.T) {
	e := newTLSEnv(t, false)
	var raw map[string]any
	e.must(e.call("GET", apitypes.TLSPath, e.dave, nil, &raw))
	if cs, ok := raw["items"].([]any); !ok || len(cs) != 0 {
		t.Fatalf("want an empty list, got %v", raw)
	}
	e.wantErr(e.call("POST", apitypes.TLSRetryPath, e.dave, apitypes.TLSRetryRequest{Hostname: docs}, nil), 404, "unknown_certificate")
	var p apitypes.Project
	e.must(e.call("GET", "/api/v1/projects/docs", e.alice, nil, &p))
	if p.ProductionTLS != nil || p.PreviewTLS != nil || p.Domains[0].TLS != nil {
		t.Fatalf("TLS reported without certificates: %+v", p)
	}
	out, _, err := e.runCLI(e.loggedInVars(e.dave), "tls", "status")
	if err != nil || out != "This server manages no certificates.\n" {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = e.runCLI(e.loggedInVars(e.alice), "project", "show", "docs")
	if err != nil || strings.Contains(out, "TLS") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestCLITLS(t *testing.T) {
	e := newTLSEnv(t, true)
	expires, next := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	base := "*." + e.cfg.BaseDomain
	e.tls.certs = []apitypes.TLSStatus{
		{Hostname: base, State: apitypes.TLSReady, ExpiresAt: &expires},
		{Hostname: e.cfg.BaseDomain, State: apitypes.TLSPending},
		{Hostname: "*." + docs, State: apitypes.TLSFailed, LastError: "MX record blocks the CNAME", NextAttempt: &next, Kind: apitypes.TLSKindPreviews, Project: "docs"},
	}
	admin := e.loggedInVars(e.dave)

	// Names that need attention come first, with the reason.
	out, _, err := e.runCLI(admin, "tls", "status")
	ls := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(ls) != 4 || !strings.HasPrefix(ls[0], "HOSTNAME") || !strings.HasPrefix(ls[1], "*."+docs+" ") ||
		!strings.Contains(ls[0], "PROJECT") || !strings.Contains(ls[1], " docs ") || !strings.Contains(ls[1], "failed") || !strings.Contains(ls[1], "MX record blocks the CNAME") || !strings.Contains(ls[2], "provisioning") || !strings.HasPrefix(ls[3], base+" ") {
		t.Fatalf("tls status: %v\n%s", err, out)
	}
	out, _, err = e.runCLI(admin, "tls", "status", "--json")
	var inv apitypes.TLSInventory
	if err != nil || json.Unmarshal([]byte(out), &inv) != nil || len(inv.Certificates) != 3 || !inv.Certificates[0].NextAttempt.Equal(next) {
		t.Fatalf("tls status --json: %v\n%s", err, out)
	}

	// Without a terminal, in CI or with --json, the name is required.
	inCI := e.loggedInVars(e.dave)
	inCI["CI"] = "true"
	if _, _, err := e.runCLI(admin, "tls", "retry"); err == nil || !strings.Contains(err.Error(), "missing <hostname>") {
		t.Fatalf("tls retry without a terminal: %v", err)
	}
	if _, _, err := e.runCLI(admin, "tls", "retry", "--json"); err == nil || !strings.Contains(err.Error(), "missing <hostname>") {
		t.Fatalf("tls retry --json: %v", err)
	}
	noPick := func(string, []cli.Choice) string { t.Error("prompted"); return "" }
	if _, err := e.runPicking(inCI, noPick, "tls", "retry"); err == nil || !strings.Contains(err.Error(), "missing <hostname>") {
		t.Fatalf("tls retry in CI: %v", err)
	}

	// On a terminal, pick one.
	out, err = e.runPicking(admin, func(prompt string, cs []cli.Choice) string {
		if prompt != "Select a hostname" || len(cs) != 3 || cs[0].Value != "*."+docs || cs[1].Value != e.cfg.BaseDomain || !strings.Contains(cs[0].Label, "failed") {
			t.Errorf("%s: %+v", prompt, cs)
		}
		return cs[0].Value
	}, "tls", "retry")
	if err != nil || out != "Retrying *."+docs+": provisioning, next attempt "+next.Local().Format("2006-01-02 15:04")+".\n" {
		t.Fatalf("tls retry: %v\n%s", err, out)
	}
	// Cancelling the picker retries nothing.
	e.tls.retried = nil
	vars := admin
	g := &cli.Globals{Stdout: &strings.Builder{}, Stderr: &strings.Builder{}, Getenv: func(k string) string { return vars[k] }}
	g.Choose = func(string, []cli.Choice) (string, error) { return "", errCancelled }
	root := cli.NewRoot(g)
	root.SetArgs([]string{"tls", "retry"})
	if err := root.Execute(); err != errCancelled || len(e.tls.retried) != 0 { //nolint:errorlint // returned as is
		t.Fatalf("cancelled retry: %v, retried %v", err, e.tls.retried)
	}

	// A healthy name reports its status, an unknown one is an error.
	out, _, err = e.runCLI(admin, "tls", "retry", base)
	if err != nil || !strings.Contains(out, "Nothing to retry: "+base+" is ready, expires") {
		t.Fatalf("tls retry of a healthy name: %v\n%s", err, out)
	}
	out, _, err = e.runCLI(admin, "tls", "retry", base, "--json")
	var st apitypes.TLSStatus
	if err != nil || json.Unmarshal([]byte(out), &st) != nil || st.Hostname != base || st.State != apitypes.TLSReady {
		t.Fatalf("tls retry --json: %v\n%s", err, out)
	}
	if _, _, err := e.runCLI(admin, "tls", "retry", "nope.example.org"); err == nil || !strings.Contains(err.Error(), "needs no certificate named") {
		t.Fatalf("tls retry of an unknown name: %v", err)
	}

	// Repo admins see their project's coverage, not the instance's.
	member := e.loggedInVars(e.alice)
	for _, args := range [][]string{{"tls", "status"}, {"tls", "retry", "*." + docs}} {
		if _, _, err := e.runCLI(member, args...); err == nil || !strings.Contains(err.Error(), "only server admins") {
			t.Fatalf("%v as a member: %v", args, err)
		}
	}
	out, _, err = e.runCLI(member, "project", "show", "docs")
	if err != nil || !strings.Contains(out, "Production TLS:     ready, expires") || !strings.Contains(out, "Preview TLS:        failed, next attempt") || !strings.Contains(out, "MX record blocks the CNAME") {
		t.Fatalf("project show: %v\n%s", err, out)
	}
	out, _, err = e.runCLI(member, "domain", "status", "docs")
	if err != nil || strings.Count(out, "  TLS: not requested (waits for DNS verification).\n") != 2 {
		t.Fatalf("domain status: %v\n%s", err, out)
	}
	out, _, err = e.runCLI(member, "domain", "status", "docs", "--json")
	if err != nil || !strings.Contains(out, `"state": "not_requested"`) {
		t.Fatalf("domain status --json: %v\n%s", err, out)
	}
}

var errCancelled = apierr.New("cancelled", "cancelled")

// The inventory puts certificates needing attention first unless another sort is asked for, across
// pages, and the CLI keeps the server's order.
func TestTLSAttentionOrder(t *testing.T) {
	e := newTLSEnv(t, true)
	e.tls.certs = []apitypes.TLSStatus{
		{Hostname: "b", State: apitypes.TLSReady},
		{Hostname: "a", State: apitypes.TLSReady},
		{Hostname: "conflict", State: apitypes.TLSNotRequested, LastError: "x"},
		{Hostname: "pending", State: apitypes.TLSPending},
		{Hostname: "renewal", State: apitypes.TLSReady, RenewalError: "x"},
		{Hostname: "failed", State: apitypes.TLSFailed},
	}
	names := func(query string) []string {
		t.Helper()
		var out []string
		for page := 1; ; page++ {
			var p apitypes.Page[apitypes.TLSStatus]
			e.must(e.call("GET", fmt.Sprintf("%s?page_size=4&page=%d%s", apitypes.TLSPath, page, query), e.dave, nil, &p))
			for _, c := range p.Items {
				out = append(out, c.Hostname)
			}
			if page*4 >= p.Total {
				return out
			}
		}
	}
	if got, want := names(""), []string{"failed", "pending", "conflict", "renewal", "a", "b"}; !slices.Equal(got, want) {
		t.Errorf("default order %v, want %v", got, want)
	}
	if got, want := names("&sort=hostname"), []string{"a", "b", "conflict", "failed", "pending", "renewal"}; !slices.Equal(got, want) {
		t.Errorf("by hostname %v, want %v", got, want)
	}
	out, _, err := e.runCLI(e.loggedInVars(e.dave), "tls", "status", "--sort", "hostname", "--order", "desc")
	ls := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(ls) != 7 || !strings.HasPrefix(ls[1], "renewal ") || !strings.HasPrefix(ls[6], "a ") {
		t.Fatalf("tls status --sort hostname --order desc: %v\n%s", err, out)
	}
}
