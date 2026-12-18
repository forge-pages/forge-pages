package format

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestTLSSummary(t *testing.T) {
	expires := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	next := expires.Add(time.Hour)
	for _, tc := range []struct {
		in   apitypes.TLSStatus
		want string
	}{
		{apitypes.TLSStatus{State: apitypes.TLSReady, ExpiresAt: &expires}, "ready, expires " + Date(expires)},
		{apitypes.TLSStatus{State: apitypes.TLSPending}, "provisioning"},
		{apitypes.TLSStatus{State: apitypes.TLSFailed, LastError: "DNS lookup\nfailed.", NextAttempt: &next}, "failed, next attempt " + Date(next) + ": DNS lookup failed"},
		// A renewal problem shows although the certificate is valid.
		{apitypes.TLSStatus{State: apitypes.TLSReady, ExpiresAt: &expires, RenewalError: "rate limited"}, "ready, expires " + Date(expires) + ": ⚠ renewal failing: rate limited"},
	} {
		if got := TLSSummary(tc.in); got != tc.want {
			t.Errorf("TLSSummary(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// A preview wildcard that was never requested says when it will be, unless DNS is in the way.
	if got := PreviewTLS(apitypes.TLSStatus{State: apitypes.TLSNotRequested}); got != "not requested (provisioned with the first preview)" {
		t.Error(got)
	}
	if got := PreviewTLS(apitypes.TLSStatus{State: apitypes.TLSNotRequested, LastError: "MX record at docs"}); got != "not requested: MX record at docs" {
		t.Error(got)
	}
}

func TestDomainTLS(t *testing.T) {
	ready := &apitypes.TLSStatus{State: apitypes.TLSReady}
	for _, tc := range []struct {
		d    apitypes.Domain
		want string
	}{
		{apitypes.Domain{Verified: true}, ""},
		{apitypes.Domain{TLS: ready}, "not requested (waits for DNS verification)"},
		{apitypes.Domain{Verified: true, TLS: ready}, "ready"},
	} {
		if got := DomainTLS(tc.d); got != tc.want {
			t.Errorf("DomainTLS(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
	ds := []apitypes.Domain{{Domain: "a.dev", Primary: true, Verified: true, TLS: ready}, {Domain: "b.dev", TLS: ready}}
	if got := DomainStates(ds); !slices.Equal(got, []string{"a.dev (primary, verified, TLS ready)", "b.dev (not verified)"}) {
		t.Error(got)
	}
}

func TestSortTLS(t *testing.T) {
	in := []apitypes.TLSStatus{
		{Hostname: "b", State: apitypes.TLSReady},
		{Hostname: "a", State: apitypes.TLSReady},
		{Hostname: "conflict", State: apitypes.TLSNotRequested, LastError: "x"},
		{Hostname: "pending", State: apitypes.TLSPending},
		{Hostname: "renewal", State: apitypes.TLSReady, RenewalError: "x"},
		{Hostname: "failed", State: apitypes.TLSFailed},
	}
	var got []string
	for _, s := range SortTLS(in) {
		got = append(got, s.Hostname)
	}
	if want := []string{"failed", "pending", "conflict", "renewal", "a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("got %s, want %s", strings.Join(got, " "), strings.Join(want, " "))
	}
	if in[0].Hostname != "b" {
		t.Fatal("the input was reordered")
	}
}
