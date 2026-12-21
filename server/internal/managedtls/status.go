package managedtls

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
)

// retryTimeout bounds Retry's database reads.
const retryTimeout = 10 * time.Second

// Ready reports whether a currently valid certificate for exactly this name is loaded and its
// routing is in place. It says nothing about who owns a custom domain.
func (m *Manager) Ready(hostname string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[hosts.Normalize(hostname)]
	return e != nil && m.isReady(e, m.certs.Status(e.name))
}

// Status describes the certificate with this name, e.g. "*.docs.pages.example.com". Names nothing
// needs are not requested.
func (m *Manager) Status(hostname string) apitypes.TLSStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status(hosts.Normalize(hostname))
}

func (m *Manager) status(name string) apitypes.TLSStatus {
	e := m.entries[name]
	if e == nil {
		out := apitypes.TLSStatus{Hostname: name, State: apitypes.TLSNotRequested}
		if label, ok := m.conflictLabel(name); ok {
			out.Kind, out.LastError = apitypes.TLSKindPreviews, m.conflicts[label]
		}
		return out
	}
	now, st := m.now(), m.certs.Status(name)
	out := apitypes.TLSStatus{
		Hostname: name, State: apitypes.TLSPending, LastError: cmp.Or(m.conflict(e), e.lastErr),
		Kind: kindNames[e.kind], Project: e.project,
	}
	if !st.NotAfter.IsZero() {
		t := st.NotAfter.UTC()
		out.ExpiresAt = &t
	}
	if st.Managed {
		out.RenewalError = st.RenewalError
	}
	busy := m.busy[name] != nil
	ready := m.isReady(e, st)
	if !ready && st.Managed && !st.Usable && out.LastError == "" {
		out.LastError = "the certificate expired" // and CertMagic keeps renewing it
		if out.RenewalError != "" {
			out.LastError += "; renewal failed: " + out.RenewalError
		}
	}
	switch {
	case ready:
		out.State, out.LastError = apitypes.TLSReady, ""
	case busy || e.retry:
	case out.LastError != "":
		out.State = apitypes.TLSFailed
	}
	if busy || e.retry {
		return out
	}
	at, ok := m.nextAttempt(e, st)
	if !ok && out.RenewalError != "" {
		at = st.RetryAt // CertMagic has its own schedule, but not before this
	}
	if at.After(now) {
		at = at.UTC().Truncate(time.Second)
		out.NextAttempt = &at
	}
	return out
}

// conflictLabel returns the label of a preview wildcard with a DNS conflict.
func (m *Manager) conflictLabel(name string) (string, bool) {
	for label := range m.conflicts {
		if m.wildcard(label) == name {
			return label, true
		}
	}
	return "", false
}

// Inventory lists the certificates the server needs: its own first, then previews and custom
// domains by name. Projects that only have a DNS conflict are listed as not requested.
func (m *Manager) Inventory() apitypes.TLSInventory {
	m.mu.Lock()
	defer m.mu.Unlock()
	kinds := make(map[string]kind, len(m.entries))
	for name, e := range m.entries {
		kinds[name] = e.kind
	}
	for label := range m.conflicts {
		if name := m.wildcard(label); m.entries[name] == nil {
			kinds[name] = kindPreviews
		}
	}
	out := apitypes.TLSInventory{Certificates: make([]apitypes.TLSStatus, 0, len(kinds))}
	for name := range kinds {
		out.Certificates = append(out.Certificates, m.status(name))
	}
	slices.SortFunc(out.Certificates, func(a, b apitypes.TLSStatus) int {
		return cmp.Or(cmp.Compare(kinds[a.Hostname], kinds[b.Hostname]), strings.Compare(a.Hostname, b.Hostname))
	})
	return out
}

// Retry asks for an attempt now and returns without waiting for it. It skips the manager's own
// backoff but not the CA's retry time, and does nothing for a healthy name.
func (m *Manager) Retry(hostname string) (apitypes.TLSStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), retryTimeout)
	defer cancel()
	if err := m.refresh(ctx); err != nil {
		return apitypes.TLSStatus{}, err
	}
	defer m.Changed()
	m.mu.Lock()
	defer m.mu.Unlock()
	name := hosts.Normalize(hostname)
	e := m.entries[name]
	if e == nil {
		if _, ok := m.conflictLabel(name); !ok {
			return apitypes.TLSStatus{}, apierr.NotFound("unknown_certificate", "the server doesn't manage a certificate for %q", hostname)
		}
		m.nextRepair = time.Time{} // looks at the records again
		return m.status(name), nil
	}
	st := m.certs.Status(name)
	ready := m.isReady(e, st)
	healthy := ready && m.status(name).RenewalError == ""
	dnsFirst := !e.routed || m.conflict(e) != ""
	limited := !dnsFirst && later(e.limited, st.RetryAt).After(m.now())
	if !healthy && !limited && m.busy[name] == nil {
		e.retry = true
		m.broadcast()
	}
	return m.status(name), nil
}
