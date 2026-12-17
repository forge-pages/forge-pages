package managedtls

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

// isReady reports whether the name is usable: a valid certificate is loaded and its routing is in
// place. Call it with mu held.
func (m *Manager) isReady(e *entry, st tlsprovider.Status) bool {
	return st.Usable && e.routed && m.conflict(e) == ""
}

func (m *Manager) conflict(e *entry) string {
	if e.label == "" {
		return ""
	}
	return m.conflicts[e.label]
}

// nextAttempt is when the manager tries the name again; zero means now. ok is false when it won't:
// the name is ready, or CertMagic renews it. Call it with mu held.
func (m *Manager) nextAttempt(e *entry, st tlsprovider.Status) (at time.Time, ok bool) {
	switch {
	case e.retry:
		return time.Time{}, true
	case m.isReady(e, st):
		return time.Time{}, false
	case !e.routed || m.conflict(e) != "":
		return e.next, true // the DNS step comes first and needs no order
	case st.Managed:
		return time.Time{}, false // expired: CertMagic owns the renewal
	}
	return later(e.next, later(e.limited, st.RetryAt)), true
}

// schedule starts all due work and returns when to look again.
func (m *Manager) schedule(ctx context.Context, wg *sync.WaitGroup) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	next := now.Add(pollInterval)

	var due []*entry
	for name, e := range m.entries {
		if m.busy[name] != nil {
			continue
		}
		at, ok := m.nextAttempt(e, m.certs.Status(name))
		switch {
		case !ok:
		case !at.After(now):
			due = append(due, e)
		case at.Before(next):
			next = at
		}
	}
	slices.SortFunc(due, func(a, b *entry) int {
		return cmp.Or(
			cmp.Compare(min(b.waiters, 1), min(a.waiters, 1)), // deploys are waiting
			cmp.Compare(a.kind, b.kind), a.next.Compare(b.next), cmp.Compare(a.name, b.name),
		)
	})
	running := map[bool]int{} // by challenge type
	for _, a := range m.busy {
		running[a.dns01]++
	}
	for _, e := range due {
		limit := maxHTTPAttempts
		if e.dns01() {
			limit = maxDNSAttempts
		}
		if running[e.dns01()] < limit { // else the attempt that ends wakes us
			running[e.dns01()]++
			m.start(ctx, wg, e)
		}
	}

	if !m.cleaning {
		m.cleaning = true
		wg.Go(func() {
			again := m.cleanup(ctx)
			m.mu.Lock()
			m.cleaning = false
			m.mu.Unlock()
			if again {
				m.Changed()
			}
		})
	}
	m.background(ctx, wg, &m.repairing, &m.nextRepair, m.repair)
	m.background(ctx, wg, &m.sweeping, &m.nextSweep, m.sweep)
	return next
}

// background starts a periodic job if it is due and not running. job returns its next run. Call it
// with mu held.
func (m *Manager) background(ctx context.Context, wg *sync.WaitGroup, running *bool, next *time.Time, job func(context.Context) time.Time) {
	if *running || next.After(m.now()) {
		return
	}
	*running = true
	wg.Go(func() {
		at := job(ctx)
		m.mu.Lock()
		*running, *next = false, at
		m.mu.Unlock()
		m.Changed()
	})
}

// start runs one attempt for e in the background. Call it with mu held.
func (m *Manager) start(ctx context.Context, wg *sync.WaitGroup, e *entry) {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	a := &attempt{cancel: cancel, dns01: e.dns01(), stage: apitypes.DeployStageCertificate}
	if e.label != "" && !e.routed {
		a.stage = apitypes.DeployStageDNS
	}
	name, retry := e.name, e.retry
	e.retry, e.tried = false, m.now()
	m.busy[name] = a
	m.broadcast()
	wg.Go(func() {
		defer cancel()
		m.finish(ctx, name, a, m.provision(ctx, name, retry))
		m.Changed()
	})
}

// provision makes one attempt at everything the name needs. retry also renews a certificate that
// is due, which is CertMagic's job otherwise.
func (m *Manager) provision(ctx context.Context, name string, retry bool) error {
	w, err := m.wanted(ctx, name)
	if err != nil {
		return err
	}
	if w.label != "" {
		// Only the DNS step holds the label's lock. A cleanup can't disturb the order: it starts
		// after the name's release, which cancels this attempt.
		unlock, err := m.labels.lock(ctx, w.label)
		if err != nil {
			return err
		}
		err = m.route(ctx, w.label)
		unlock()
		if err != nil {
			return err
		}
		m.mu.Lock()
		if a := m.busy[name]; a != nil {
			a.stage = apitypes.DeployStageCertificate
		}
		m.broadcast()
		m.mu.Unlock()
		// The DNS step took a while: look again before ordering.
		if w, err = m.wanted(ctx, name); err != nil {
			return err
		}
	}
	switch st := m.certs.Status(name); {
	case st.Managed && retry:
		return m.certs.Renew(ctx, name)
	case st.Managed || st.Usable:
		return nil
	}
	if w.candidate {
		if err := m.markCreated(ctx, db.MarkReservationResourcesParams{Certificate: 1, Token: w.owner}); err != nil {
			return err
		}
	}
	return m.certs.Issue(ctx, name)
}

// route ensures the DNS records of a label whose previews are needed. Call it with the label's lock.
func (m *Manager) route(ctx context.Context, label string) error {
	name := m.wildcard(label)
	w, err := m.wanted(ctx, name)
	if err != nil {
		return err
	}
	if !w.checked {
		if err := m.dns.Check(ctx, label); err != nil {
			return &dnsError{err}
		}
		if err := m.markChecked(ctx, w); err != nil {
			return err
		}
	}
	before := func(project, wildcard bool) error {
		w, err := m.wanted(ctx, name)
		if err != nil || !w.candidate { // a project's deletion cleans up without being told
			return err
		}
		return m.markCreated(ctx, db.MarkReservationResourcesParams{ProjectRecord: flag(project), WildcardRecord: flag(wildcard), Token: w.owner})
	}
	if err := m.dns.Ensure(ctx, label, before); err != nil {
		if errors.Is(err, errReleased) {
			return errReleased
		}
		return &dnsError{err}
	}
	m.setResolved(label, true)
	return nil
}

func (m *Manager) markChecked(ctx context.Context, w want) error {
	var n int64
	var err error
	if w.candidate {
		n, err = m.store.MarkReservationChecked(ctx, w.owner)
	} else {
		n, err = m.store.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: w.owner, Name: w.label})
	}
	if err == nil && n == 0 {
		return errReleased
	}
	return err
}

// markCreated records what an attempt is about to create for a reservation. It fails with
// errReleased if the reservation was committed, dropped or taken over: the next attempt then starts
// from the new owner.
func (m *Manager) markCreated(ctx context.Context, p db.MarkReservationResourcesParams) error {
	n, err := m.store.MarkReservationResources(ctx, p)
	if err == nil && n == 0 {
		return errReleased
	}
	return err
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// setResolved records that nothing is in the label's way. routed tells that the records its previews
// need are in place too.
func (m *Manager) setResolved(label string, routed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[m.wildcard(label)]
	if _, ok := m.conflicts[label]; ok {
		delete(m.conflicts, label)
		m.log.Info("DNS conflict resolved", "project", label)
		if e != nil {
			e.next, e.lastErr = time.Time{}, "" // try again at once
		}
	}
	if e != nil && routed {
		e.routed = true
	}
	m.broadcast()
}

// setConflict records that DNS records the server must not change are in the label's way.
func (m *Manager) setConflict(label, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conflicts[label] == msg {
		return
	}
	m.conflicts[label] = msg
	m.log.Warn("DNS records conflict with a project's hosts", "project", label, "err", msg)
	if e := m.entries[m.wildcard(label)]; e != nil {
		e.next = m.now().Add(conflictInterval)
	}
	m.broadcast()
}

// finish records an attempt's outcome.
func (m *Manager) finish(ctx context.Context, name string, a *attempt, err error) {
	m.refreshMu.Lock() // a name that is being added back must not be released again
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	e := m.entries[name]
	m.mu.Unlock()
	dropped := a.cancelled || errors.Is(err, errReleased) || errors.Is(err, tlsprovider.ErrReleased) || errors.Is(ctx.Err(), context.Canceled)
	if msg, ok := isConflict(err); ok && e != nil && e.label != "" && !dropped {
		m.setConflict(e.label, msg)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.broadcast()
	delete(m.busy, name)
	if e == nil {
		m.certs.Release(name) // the attempt may have loaded it after the release
		return
	}
	if dropped {
		return // not a failure: the next look at the intent decides
	}
	st := m.certs.Status(name)
	if err == nil && !st.Usable && !st.Managed {
		err = errors.New("no usable certificate was stored")
	}
	if err == nil {
		e.failures, e.lastErr, e.next, e.limited = 0, "", time.Time{}, time.Time{}
		return
	}
	text := tlsError(err)
	if m.isReady(e, st) { // a renewal before it is urgent: CertMagic tries again
		m.log.Warn("certificate renewal failed", "certificate", name, "err", text)
		return
	}
	e.failures++
	e.lastErr = text
	e.next = m.now().Add(retryDelay(err, e.failures))
	if at, ok := tlsprovider.RetryAt(err); ok {
		var d *dnsError
		if errors.As(err, &d) {
			e.next = later(e.next, at)
		} else {
			e.limited = at
		}
	}
	attrs := []any{"certificate", name, "err", text, "failures", e.failures}
	if at, ok := m.nextAttempt(e, st); ok {
		attrs = append(attrs, "next_attempt", at)
	}
	m.log.Warn("certificate attempt failed", attrs...)
}

// observe logs certificates that became usable, expired, or are about to.
func (m *Manager) observe() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for name, e := range m.entries {
		st := m.certs.Status(name)
		switch ready := m.isReady(e, st); {
		case ready && !e.ready:
			m.log.Info("certificate ready", "certificate", name, "expires", st.NotAfter)
			e.ready, e.failures, e.lastErr = true, 0, ""
		case !ready && e.ready:
			m.log.Error("certificate no longer usable", "certificate", name, "expired", !st.Usable, "dns_conflict", m.conflict(e))
			e.ready = false
			m.broadcast()
		}
		if st.Usable && st.RenewalError != "" && now.Sub(e.warned) >= expiryWarning {
			m.log.Warn("certificate not renewed yet", "certificate", name, "expires", st.NotAfter, "err", st.RenewalError)
			e.warned = now
		}
	}
}
