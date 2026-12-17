package managedtls

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

const (
	// repairInterval is how often the DNS records of all projects are compared with the intent.
	repairInterval = 15 * time.Minute
	// repairRetry applies after a pass that failed.
	repairRetry = 5 * time.Minute
	// sweepInterval is how often the disk is searched for certificates nothing needs.
	sweepInterval = 24 * time.Hour
	sweepRetry    = 10 * time.Minute

	maxCleanupBackoff = time.Hour
	// cleanupPostpone applies while a name is in use in a way that may end soon.
	cleanupPostpone = time.Minute
)

var (
	// errHeld stops a cleanup: a project uses the name again.
	errHeld = errors.New("the name is in use again")
	// errReserved postpones a cleanup: the name is reserved for a rename that may still fail.
	errReserved = errors.New("the name is reserved for a rename")
)

// cleanup works through the released names that may still have records or certificates. The rows
// survive restarts; a failed one is retried with backoff. done tells that some are finished.
func (m *Manager) cleanup(ctx context.Context) (done bool) {
	rows, err := m.store.ListDueCleanups(ctx, m.now().Unix())
	if err != nil {
		if ctx.Err() == nil {
			m.log.Error("reading the pending TLS cleanups", "err", err)
		}
		return done
	}
	if len(rows) == 0 {
		return done
	}
	// The rows may be newer than the last look at the intent, and material in use isn't purged.
	if err := m.refresh(ctx); err != nil {
		return done
	}
	for _, c := range rows {
		err := m.clean(ctx, c)
		if ctx.Err() != nil {
			return done
		}
		retry := db.RetryCleanupParams{ID: c.ID}
		switch {
		case err == nil || errors.Is(err, errHeld):
			if err := m.store.CompleteCleanup(ctx, c.ID); err != nil {
				m.log.Error("completing a TLS cleanup", "name", c.Name, "err", err)
			} else {
				done = true
				m.log.Info("released name cleaned up", "kind", c.Kind, "name", c.Name)
			}
			continue
		case errors.Is(err, errReserved) || errors.Is(err, tlsprovider.ErrInUse):
			retry.NextAttemptAt = m.now().Add(cleanupPostpone).Unix()
		default:
			at := m.now().Add(backoff(int(c.Attempts)+1, minBackoff, maxCleanupBackoff))
			if t, ok := tlsprovider.RetryAt(err); ok {
				at = later(at, t)
			}
			retry.LastError, retry.NextAttemptAt = tlsError(err), at.Unix()
			m.log.Warn("cleaning up a released name failed", "kind", c.Kind, "name", c.Name, "err", err, "next_attempt", at)
		}
		if err := m.store.RetryCleanup(ctx, retry); err != nil {
			m.log.Error("rescheduling a TLS cleanup", "name", c.Name, "err", err)
		}
	}
	return done
}

// clean removes what one released name left behind. Every step checks first that the name hasn't
// been taken again: a recreated project owns the records and the certificate then.
func (m *Manager) clean(ctx context.Context, c db.TLSCleanup) error {
	if c.Kind == store.CleanupDomain { // never touches a custom domain's DNS
		return m.purge(ctx, c.Name)
	}
	free := func(ctx context.Context) error { return m.free(ctx, c.Name) }
	if err := free(ctx); errors.Is(err, errHeld) && c.Certificate == 1 {
		// The new project may not need previews, and then not the certificate either.
		return cmp.Or(m.purge(ctx, m.wildcard(c.Name)), errHeld)
	} else if err != nil {
		return err
	}
	// Ends once an attempt that was cancelled with the release is gone.
	unlock, err := m.labels.lock(ctx, c.Name)
	if err != nil {
		return err
	}
	defer unlock()
	if err := free(ctx); err != nil {
		return err
	}
	if c.Certificate == 1 {
		if err := m.purge(ctx, m.wildcard(c.Name)); err != nil {
			return err
		}
	}
	if c.ProjectRecord == 0 && c.WildcardRecord == 0 {
		return nil
	}
	// The name may be registered again at any moment. Its previews then have to wait until their
	// records are back; they can't be created before this lock is released.
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.removals++
		if e := m.entries[m.wildcard(c.Name)]; e != nil {
			e.routed = false
		}
	}()
	err = m.dns.Remove(ctx, c.Name, c.ProjectRecord == 1, c.WildcardRecord == 1, free)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errHeld):
		return errHeld
	case errors.Is(err, errReserved):
		return errReserved
	}
	return &dnsError{err}
}

// free returns nil if no project is bound to label and none is being renamed to it.
func (m *Manager) free(ctx context.Context, label string) error {
	if _, err := m.store.GetReservationByName(ctx, label); err == nil {
		return errReserved
	} else if !store.IsNotFound(err) {
		return err
	}
	if _, err := m.store.GetProjectByName(ctx, label); err == nil {
		return errHeld
	} else if !store.IsNotFound(err) {
		return err
	}
	return nil
}

// purge deletes a released certificate and its key.
func (m *Manager) purge(ctx context.Context, name string) error {
	err := m.certs.Purge(ctx, name, func(ctx context.Context) error {
		_, err := m.wanted(ctx, name)
		if errors.Is(err, errReleased) {
			return nil
		}
		if err == nil {
			return errHeld
		}
		return err
	})
	if errors.Is(err, errHeld) {
		return errHeld
	}
	return err
}

// sweep deletes stored certificates nothing needs, e.g. after a restored backup. Released names are
// cleaned up by their own rows.
func (m *Manager) sweep(ctx context.Context) time.Time {
	next := m.now().Add(sweepInterval)
	stored, err := m.certs.Stored(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("listing the stored certificates", "err", err)
		}
		return m.now().Add(sweepRetry)
	}
	for _, name := range stored {
		_, err := m.wanted(ctx, name)
		if err == nil {
			continue
		}
		if errors.Is(err, errReleased) {
			err = m.purge(ctx, name)
		}
		switch {
		case ctx.Err() != nil:
			return next
		case err == nil:
			m.log.Info("unused certificate deleted", "certificate", name)
		case !errors.Is(err, errHeld):
			m.log.Warn("deleting an unused certificate", "certificate", name, "err", err)
			next = m.now().Add(sweepRetry)
		}
	}
	return next
}

// repair compares every project's DNS records with the intent. It reads the zone once and changes
// only projects whose records are off.
func (m *Manager) repair(ctx context.Context) time.Time {
	projects, err := m.store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return m.now().Add(repairInterval)
	}
	removals := m.removalCount()
	zone, err := m.dns.Zone(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("DNS records can't be checked", "err", err)
		}
		return m.now().Add(repairRetry)
	}
	wait := repairInterval
	for _, p := range projects {
		if m.removalCount() != removals {
			return m.now() // a name was cleaned up meanwhile: start over with a new snapshot
		}
		if err := m.repairProject(ctx, zone, p); err != nil {
			if ctx.Err() != nil {
				break
			}
			m.log.Warn("repairing a project's DNS records", "project", p.Name, "err", err)
			wait = repairRetry
		}
	}
	return m.now().Add(wait)
}

func (m *Manager) removalCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.removals
}

func (m *Manager) repairProject(ctx context.Context, zone Zone, p db.Project) error {
	if p.NamesChecked == 0 {
		// Created before managed TLS: report what is in the way and change nothing.
		if err := zone.Conflicts(p.Name); err != nil {
			if msg, ok := isConflict(err); ok {
				m.setConflict(p.Name, msg)
				return nil
			}
			return err
		}
		n, err := m.store.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: p.Name})
		if err != nil || n == 0 {
			return err
		}
		m.setResolved(p.Name, false)
	}
	if zone.Routed(p.Name, p.PreviewWildcard == 1) {
		m.setResolved(p.Name, p.PreviewWildcard == 1)
		return nil
	}
	unlock, ok := m.labels.tryLock(p.Name)
	if !ok {
		return nil // an attempt or a cleanup is at work on the same records
	}
	defer unlock()
	// The snapshot is older than the lock.
	cur, err := m.store.GetProjectByStableID(ctx, p.StableID)
	if store.IsNotFound(err) || err == nil && (cur.Name != p.Name || cur.NamesChecked == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	if cur.PreviewWildcard == 1 {
		err = m.route(ctx, cur.Name)
	} else if err = m.dns.RepairProduction(ctx, cur.Name); err == nil {
		m.setResolved(cur.Name, false)
	}
	if errors.Is(err, errReleased) {
		return nil
	}
	if msg, ok := isConflict(err); ok {
		m.setConflict(cur.Name, msg)
		return nil
	}
	return err
}
