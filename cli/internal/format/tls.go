package format

import (
	"cmp"
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// TLSState is a certificate's state in a word or two.
func TLSState(s apitypes.TLSStatus) string {
	switch s.State {
	case apitypes.TLSPending:
		return "provisioning"
	case apitypes.TLSNotRequested:
		return "not requested"
	}
	return s.State // ready, failed, or a state this version doesn't know
}

// TLSProblem is what's wrong with a certificate on one line, or "". A renewal problem shows even
// while the current certificate is still valid.
func TLSProblem(s apitypes.TLSStatus) string {
	var out []string
	if s.LastError != "" {
		out = append(out, clause(s.LastError))
	}
	if s.RenewalError != "" {
		out = append(out, "⚠ renewal failing: "+clause(s.RenewalError))
	}
	return strings.Join(out, "; ")
}

// TLSSummary describes a certificate in one line: its state, expiry, next attempt and problems.
func TLSSummary(s apitypes.TLSStatus) string {
	out := TLSState(s)
	if s.ExpiresAt != nil {
		out += ", expires " + Date(*s.ExpiresAt)
	}
	if s.NextAttempt != nil {
		out += ", next attempt " + Date(*s.NextAttempt)
	}
	if p := TLSProblem(s); p != "" {
		out += ": " + p
	}
	return out
}

// PreviewTLS is TLSSummary for a project's preview wildcard, which waits for the first preview.
func PreviewTLS(s apitypes.TLSStatus) string {
	if s.State == apitypes.TLSNotRequested && TLSProblem(s) == "" {
		return "not requested (provisioned with the first preview)"
	}
	return TLSSummary(s)
}

// DomainTLS is TLSSummary for a custom domain, whose certificate waits for DNS verification. It is
// "" when the server manages no certificates.
func DomainTLS(d apitypes.Domain) string {
	switch {
	case d.TLS == nil:
		return ""
	case !d.Verified:
		return "not requested (waits for DNS verification)"
	}
	return TLSSummary(*d.TLS)
}

// TLSRetryMessage describes what retrying a certificate did.
func TLSRetryMessage(s apitypes.TLSStatus) string {
	if s.State == apitypes.TLSReady && s.RenewalError == "" {
		return "Nothing to retry: " + s.Hostname + " is " + TLSSummary(s) + "."
	}
	return "Retrying " + s.Hostname + ": " + TLSSummary(s) + "."
}

// SortTLS returns the certificates with those needing attention first: failed, provisioning,
// failing renewal, then the rest, each by name.
func SortTLS(cs []apitypes.TLSStatus) []apitypes.TLSStatus {
	rank := func(s apitypes.TLSStatus) int {
		switch {
		case s.State == apitypes.TLSFailed:
			return 0
		case s.State == apitypes.TLSPending:
			return 1
		case TLSProblem(s) != "":
			return 2
		}
		return 3
	}
	out := slices.Clone(cs)
	slices.SortFunc(out, func(a, b apitypes.TLSStatus) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.Hostname, b.Hostname))
	})
	return out
}

// clause puts an error on one line without a final period, to fit in a table cell or a sentence.
func clause(s string) string { return strings.TrimRight(strings.Join(strings.Fields(s), " "), ".") }
