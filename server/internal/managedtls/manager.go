// Package managedtls decides which certificates and DNS records the server needs and keeps them in
// place (spec 10). SQLite and the server config hold the intent, the provider holds the material.
//
// Each certificate has one retry owner: the Manager until a name has its first certificate, then
// CertMagic, which renews it. Nothing here runs in response to a visitor's request.
package managedtls

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

const (
	// pollInterval bounds how long a change nobody announced stays unnoticed: expiry, due cleanups.
	pollInterval = time.Minute
	// attemptTimeout ends a hung provisioning attempt.
	attemptTimeout = 10 * time.Minute
	// closeTimeout bounds how long Run waits for the provider to remove its challenges.
	closeTimeout = 20 * time.Second
	// expiryWarning is how often a certificate with renewal trouble is logged.
	expiryWarning = 24 * time.Hour
	// Concurrent attempts per challenge type. A hung DNS provider never holds up HTTP-01 names.
	maxDNSAttempts  = 3
	maxHTTPAttempts = 3
)

// DNS manages the records of project names. A label is a project name, or a name reserved for one.
type DNS interface {
	// Check fails with a *tlsprovider.ConflictError if a new project can't use the label.
	Check(ctx context.Context, label string) error
	// Ensure provisions the records previews need. It calls before ahead of creating a missing one.
	Ensure(ctx context.Context, label string, before func(project, wildcard bool) error) error
	// RepairProduction removes managed records that hide the operator's wildcard.
	RepairProduction(ctx context.Context, label string) error
	// Remove deletes matching records, calling guard before each deletion.
	Remove(ctx context.Context, label string, project, wildcard bool, guard func(context.Context) error) error
	// Zone reads all records at once.
	Zone(ctx context.Context) (Zone, error)
}

// Zone is a snapshot of the DNS zone.
type Zone interface {
	// Conflicts is DNS.Check on the snapshot.
	Conflicts(label string) error
	// Routed reports whether the label's records are what Ensure or RepairProduction would leave.
	Routed(label string, preview bool) bool
}

// Certificates holds the certificates on disk and in memory, see tlsprovider.Certificates.
type Certificates interface {
	Load(ctx context.Context, name string) (tlsprovider.Status, error)
	Issue(ctx context.Context, name string) error
	Renew(ctx context.Context, name string) error
	Status(name string) tlsprovider.Status
	Release(name string)
	Purge(ctx context.Context, name string, guard func(context.Context) error) error
	Stored(ctx context.Context) ([]string, error)
	GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error)
	HTTPChallengeHandler(next http.Handler) http.Handler
}

// Options are the Manager's dependencies.
type Options struct {
	Store        *store.Store
	BaseDomain   string
	Names        []string // certificates the server needs whatever the database says
	DNS          DNS
	Certificates Certificates
	Close        func(context.Context) error // stops the provider; may be nil
	Log          *slog.Logger
	Now          func() time.Time
}

// Manager provisions and retires certificates and DNS records.
type Manager struct {
	store *store.Store
	base  string
	names []string
	dns   DNS
	certs Certificates
	log   *slog.Logger
	now   func() time.Time

	closeOnce sync.Once
	closeFn   func(context.Context) error
	closeErr  error

	wake    chan struct{} // asks Run for another look
	stopped chan struct{} // closed when Run ends

	labels keyedLock // serialises DNS work per project label

	// refreshMu makes reading the intent and applying it one step, so an older snapshot never
	// overwrites a newer one. It is taken before mu.
	refreshMu sync.Mutex

	mu        sync.Mutex
	changed   chan struct{} // closed and replaced on every state change
	entries   map[string]*entry
	busy      map[string]*attempt
	conflicts map[string]string // label → DNS records in the way

	// Background jobs, at most one of each.
	cleaning, repairing, sweeping bool
	nextRepair, nextSweep         time.Time
	// removals counts finished record removals: a zone read before one may show records that are gone.
	removals int
}

// entry is a certificate the server needs.
type entry struct {
	want
	// routed tells that the DNS records the name needs are in place.
	routed   bool
	failures int
	lastErr  string
	tried    time.Time
	next     time.Time // earliest next attempt; zero: now
	limited  time.Time // the CA refuses orders until then
	retry    bool      // an administrator asked for an attempt
	waiters  int       // deploys waiting for the name
	ready    bool      // as last logged
	warned   time.Time // last renewal warning
}

// attempt is provisioning work in progress. It outlives its entry if the name is released.
type attempt struct {
	cancel    context.CancelFunc
	cancelled bool
	dns01     bool
	stage     string
}

// New returns a Manager. Call Load, then Run.
func New(o Options) *Manager {
	return &Manager{
		store: o.Store, base: o.BaseDomain, names: o.Names, dns: o.DNS, certs: o.Certificates, closeFn: o.Close, log: o.Log, now: o.Now,
		wake: make(chan struct{}, 1), stopped: make(chan struct{}), changed: make(chan struct{}),
		entries: map[string]*entry{}, busy: map[string]*attempt{}, conflicts: map[string]string{},
	}
}

// Open returns a Manager on Let's Encrypt and Porkbun as configured. It makes no network requests.
func Open(cfg *config.Server, st *store.Store, sites *sitestore.Store, log *slog.Logger, now func() time.Time, endpoints tlsprovider.Endpoints) (*Manager, error) {
	m := New(Options{Store: st, BaseDomain: cfg.BaseDomain, Names: cfg.CertificateNames(), Log: log, Now: now})
	p, err := tlsprovider.New(tlsprovider.Options{
		BaseDomain: cfg.BaseDomain, Zone: cfg.TLS.Porkbun.Zone, Email: cfg.TLS.Email, Staging: cfg.TLS.Staging,
		APIKey: cfg.TLS.Porkbun.APIKey, SecretAPIKey: cfg.TLS.Porkbun.SecretAPIKey,
		Dir: sites.TLSDir(), Lock: sites.LockTLS, HTTPListen: cfg.Listen, Logger: log,
		OnEvent: m.onEvent, Endpoints: endpoints,
	})
	if err != nil {
		return nil, err
	}
	m.dns, m.certs, m.closeFn = providerDNS{p.DNS}, p.Certificates, p.Close
	return m, nil
}

// providerDNS returns the provider's zone as the interface.
type providerDNS struct{ *tlsprovider.DNS }

func (d providerDNS) Zone(ctx context.Context) (Zone, error) {
	z, err := d.DNS.Zone(ctx)
	if err != nil {
		return nil, err
	}
	return z, nil
}

// onEvent hears about renewals. It must not block or call the provider.
func (m *Manager) onEvent(e tlsprovider.Event) {
	switch e.Kind {
	case tlsprovider.EventRenewed:
		m.log.Info("certificate renewed", "certificate", e.Name)
	case tlsprovider.EventRenewalFailed:
		m.log.Warn("certificate renewal failed", "certificate", e.Name, "err", e.Err)
	}
	m.Changed()
}

// Load reads the intent and the stored certificates, so covered hosts work before any network
// request. Call it once, before Run and before deploys are accepted.
func (m *Manager) Load(ctx context.Context) error {
	if n, err := m.store.AbandonReservations(ctx, m.now().Unix()); err != nil {
		return err
	} else if n > 0 {
		m.log.Info("renames interrupted by the restart were abandoned", "count", n)
	}
	cleanups, err := m.store.ListCleanups(ctx)
	if err != nil {
		return err
	}
	if err := m.refresh(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, e := range m.entries {
		// A wildcard is only issued after its records exist, so a stored one proves they did.
		e.routed = e.label == "" || m.certs.Status(name).Usable
	}
	for _, c := range cleanups { // unless their removal had begun
		if e := m.entries[m.wildcard(c.Name)]; e != nil && c.Kind == store.CleanupProject {
			e.routed = false
		}
	}
	return nil
}

// Run provisions, repairs and cleans up until ctx ends. It returns once its work has stopped.
func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for ctx.Err() == nil {
		if err := m.refresh(ctx); err != nil && ctx.Err() == nil {
			m.log.Error("reading the required certificates", "err", err)
		}
		next := m.schedule(ctx, &wg)
		m.observe()
		t := time.NewTimer(min(pollInterval, max(next.Sub(m.now()), 0)))
		select {
		case <-ctx.Done():
		case <-m.wake:
		case <-t.C:
		}
		t.Stop()
	}
	close(m.stopped)
	wg.Wait()
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	if err := m.Close(cctx); err != nil {
		m.log.Warn("stopping certificate management", "err", err)
	}
}

// Close stops the provider. Run does this itself.
func (m *Manager) Close(ctx context.Context) error {
	m.closeOnce.Do(func() {
		if m.closeFn != nil {
			m.closeErr = m.closeFn(ctx)
		}
	})
	return m.closeErr
}

// Changed asks for another look at the intent. It doesn't block.
func (m *Manager) Changed() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// broadcast wakes the deploys that wait. Call it with mu held.
func (m *Manager) broadcast() {
	close(m.changed)
	m.changed = make(chan struct{})
}

// GetCertificate selects a loaded, currently valid certificate. It never requests one.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	return m.certs.GetCertificate(hello)
}

// HTTPChallengeHandler answers active HTTP-01 challenges and passes other requests to next.
func (m *Manager) HTTPChallengeHandler(next http.Handler) http.Handler {
	return m.certs.HTTPChallengeHandler(next)
}
