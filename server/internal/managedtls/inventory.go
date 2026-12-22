package managedtls

import (
	"context"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/store"
)

// kind orders the inventory.
type kind int

const (
	kindServer   kind = iota // the API host, the base domain and production sites
	kindPreviews             // a project's previews
	kindDomain               // a verified custom domain
)

// names are the kinds as the API reports them.
var kindNames = map[kind]string{kindServer: apitypes.TLSKindServer, kindPreviews: apitypes.TLSKindPreviews, kindDomain: apitypes.TLSKindDomain}

// want is why the server needs a certificate.
type want struct {
	name  string // certificate name
	kind  kind
	label string // project name or reserved name, for kindPreviews
	// project is the name of the project the certificate is for, for kindPreviews and kindDomain.
	project string
	// owner is the project's stable ID, the reservation's token or the domain claim's challenge.
	owner     string
	candidate bool // label is reserved for a rename
	checked   bool // label passed the DNS conflict check
}

// dns01 reports whether the certificate needs the DNS-01 challenge.
func (w want) dns01() bool { return strings.HasPrefix(w.name, "*.") }

// wildcard is the certificate name of a label's previews.
func (m *Manager) wildcard(label string) string { return "*." + hosts.Site(label, 0, m.base) }

// intent reads every certificate the server needs now, by name.
func (m *Manager) intent(ctx context.Context) (map[string]want, error) {
	rows, err := m.store.ListDesiredCertificates(ctx)
	if err != nil {
		return nil, err
	}
	wants := make(map[string]want, len(rows)+len(m.names))
	for _, r := range rows {
		w := want{name: r.Name, kind: kindDomain, owner: r.Owner, checked: r.NamesChecked == 1, project: r.Project}
		if r.Kind != store.CertificateDomain {
			w.name, w.kind, w.label, w.candidate = m.wildcard(r.Name), kindPreviews, r.Name, r.Kind == store.CertificateCandidate
		}
		wants[w.name] = w
	}
	for _, name := range m.names { // last, so a claim of the server's own host doesn't take it over
		wants[name] = want{name: name, kind: kindServer}
	}
	return wants, nil
}

// wanted reads whether name is still needed, and why.
func (m *Manager) wanted(ctx context.Context, name string) (want, error) {
	wants, err := m.intent(ctx)
	if err != nil {
		return want{}, err
	}
	w, ok := wants[name]
	if !ok {
		return want{}, errReleased
	}
	return w, nil
}

// refresh applies the current intent: it loads what is stored for new names and stops serving and
// renewing released ones.
func (m *Manager) refresh(ctx context.Context) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	wants, err := m.intent(ctx)
	if err != nil {
		return err
	}
	projects, err := m.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	labels := map[string]bool{}
	for _, p := range projects {
		labels[p.Name] = true
	}

	m.mu.Lock()
	var added, released []string
	for name := range wants {
		if m.entries[name] == nil {
			added = append(added, name)
		}
	}
	for name, e := range m.entries {
		if _, ok := wants[name]; ok {
			continue
		}
		released = append(released, name)
		delete(m.entries, name)
		if a := m.busy[name]; a != nil {
			a.cancelled = true
			a.cancel()
		}
		m.log.Info("certificate released", "certificate", e.name)
	}
	m.mu.Unlock()

	for _, name := range released {
		m.certs.Release(name)
	}
	for _, name := range added {
		if _, err := m.certs.Load(ctx, name); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The first attempt runs into the same problem and reports it.
			m.log.Warn("loading a stored certificate", "certificate", name, "err", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for name, w := range wants {
		labels[w.label] = true
		e := m.entries[name]
		if e == nil {
			m.entries[name] = &entry{want: w, routed: w.label == ""}
			continue
		}
		if e.owner != w.owner && (!e.candidate || w.candidate) {
			// Someone else's failures don't delay the new owner. A CA limit on the name still does.
			e.failures, e.lastErr, e.next, e.retry = 0, "", e.limited, false
		}
		e.want = w
	}
	for label := range m.conflicts {
		if !labels[label] {
			delete(m.conflicts, label)
		}
	}
	m.broadcast()
	return nil
}
