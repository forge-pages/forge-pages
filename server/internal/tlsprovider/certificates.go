package tlsprovider

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3/acme"
	"go.uber.org/zap"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// Certificates loads, requests, renews and serves certificates. Only names that were loaded or
// issued and not released since are served.
type Certificates struct {
	dns     *DNS
	log     *slog.Logger
	onEvent func(Event)

	cache          *certmagic.Cache
	http, wildcard *certmagic.Config // one per challenge type, sharing cache, storage and account
	storage        *storage
	other          *storage // the environment not in use; only Purge touches it

	ops keyedMutex // serializes the operations on a name

	stop    sync.Once
	stopped chan struct{} // closed when no more renewals start

	mu    sync.RWMutex
	names map[string]*entry
}

// entry is a name in use.
type entry struct {
	released context.Context // done once the name is released
	release  context.CancelFunc

	issuing         bool // Issue reports the result itself
	retryAt         time.Time
	renewalError    string
	renewalFailedAt time.Time
}

// orderTimeout bounds how long the certificate authority may take for one step of an order.
const orderTimeout = 2 * time.Minute

func newCertificates(o Options, ca string, solver *dnsSolver, active, other *storage) (*Certificates, error) {
	host, port, err := listenAddress(o.HTTPListen)
	if err != nil {
		return nil, err
	}
	c := &Certificates{dns: solver.dns, log: o.Logger, onEvent: o.OnEvent, storage: active, other: other, names: map[string]*entry{}, stopped: make(chan struct{})}
	if c.onEvent == nil {
		c.onEvent = func(Event) {}
	}
	logger := zap.New(&logCore{log: o.Logger})
	c.cache = certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(cert certmagic.Certificate) (*certmagic.Config, error) { return c.config(cert.Names[0]), nil },
		Logger:           logger, RenewCheckInterval: o.renewCheck,
	})
	config := func(issuer certmagic.ACMEIssuer) *certmagic.Config {
		cfg := certmagic.New(c.cache, certmagic.Config{
			Storage: active, Logger: logger, OnEvent: c.event,
			OCSP: certmagic.OCSPConfig{DisableStapling: true}, // Let's Encrypt has no OCSP
		})
		issuer.CA, issuer.Email, issuer.Agreed = ca, o.Email, true
		issuer.TrustedRoots, issuer.Logger, issuer.CertObtainTimeout = o.Endpoints.ACMERoots, logger, orderTimeout
		issuer.DisableTLSALPNChallenge = true
		// Challenges are answered from memory. Keeping them in the storage is for clusters.
		issuer.DisableDistributedSolvers = true
		iss := certmagic.NewACMEIssuer(cfg, issuer)
		// The default would send retries to the staging environment first.
		iss.TestCA = ""
		// The issuer isn't wrapped: CertMagic announces renewals as such, which exempts them from
		// rate limits, only if it recognizes the type.
		cfg.Issuers = []certmagic.Issuer{iss}
		return cfg
	}
	c.http = config(certmagic.ACMEIssuer{ListenHost: host, AltHTTPPort: port})
	c.wildcard = config(certmagic.ACMEIssuer{DNS01Solver: solver, DisableHTTPChallenge: true})
	return c, nil
}

func (c *Certificates) config(name string) *certmagic.Config {
	if strings.HasPrefix(name, "*.") {
		return c.wildcard
	}
	return c.http
}

// checkName allows host names, and the wildcards of the base and of projects.
func (c *Certificates) checkName(name string) error {
	host, wildcard := strings.CutPrefix(name, "*.")
	switch {
	case !repoconfig.ValidDomain(host) || net.ParseIP(host) != nil:
		return fmt.Errorf("invalid certificate name %q", name)
	case !wildcard:
		return nil
	}
	_, _, err := c.dns.challengeNames(challengeLabel + host)
	if err != nil {
		return fmt.Errorf("%s is not a wildcard of the base domain or a project", name)
	}
	return nil
}

// begin starts an operation on a name and puts the name into use. The operation's context ends when
// the name is released.
func (c *Certificates) begin(ctx context.Context, name string) (context.Context, *entry, func(), error) {
	if err := c.checkName(name); err != nil {
		return nil, nil, nil, err
	}
	unlock, err := c.ops.lock(ctx, name)
	if err != nil {
		return nil, nil, nil, err
	}
	c.mu.Lock()
	e := c.names[name]
	if e == nil {
		// A renewal that was in progress when the name was released can have loaded its result since.
		c.evict(name)
		e = &entry{}
		e.released, e.release = context.WithCancel(context.Background())
		c.names[name] = e
	}
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.released, cancel)
	return ctx, e, func() { stop(); cancel(); unlock() }, nil
}

// Load puts a name into use and loads its stored certificate, without any network request. Without
// a usable one the status says so, and Issue requests it. An error means the storage can't be read.
func (c *Certificates) Load(ctx context.Context, name string) (Status, error) {
	ctx, _, end, err := c.begin(ctx, name)
	if err != nil {
		return Status{Name: name}, safe(err, time.Now())
	}
	defer end()
	if _, err := c.load(ctx, name); err != nil {
		return c.Status(name), safe(err, time.Now())
	}
	return c.Status(name), nil
}

// load reads the stored certificate unless one is loaded. broken means the stored files can't be
// used. A certificate that isn't valid now isn't kept, so that only Issue tries to replace it.
func (c *Certificates) load(ctx context.Context, name string) (broken bool, err error) {
	if c.Status(name).Managed {
		return false, nil
	}
	cert, err := c.config(name).CacheManagedCertificate(ctx, name)
	var pathErr *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case errors.As(err, &pathErr):
		return false, err
	case err != nil:
		c.log.Warn("the stored certificate is unusable and will be replaced", "name", name, "error", safe(err, time.Now()))
		return true, nil
	case !slices.Equal(cert.Names, []string{name}):
		c.cache.Remove([]string{cert.Hash()})
		c.log.Warn("the stored certificate is for another name and will be replaced", "name", name)
		return true, nil
	case !valid(cert, time.Now()):
		c.evict(name)
	}
	return false, nil
}

// Issue makes one attempt to get a usable certificate for a name and puts the name into use. It
// returns nil at once if there already is one. The caller decides about further attempts, except
// for a loaded certificate that has expired: CertMagic keeps trying to renew that.
func (c *Certificates) Issue(ctx context.Context, name string) error {
	caller := ctx
	ctx, e, end, err := c.begin(ctx, name)
	if err != nil {
		return safe(err, time.Now())
	}
	defer end()
	broken, err := c.load(ctx, name)
	if err != nil {
		return safe(err, time.Now())
	}
	status := c.Status(name)
	if status.Usable {
		return nil
	}
	if err := waitForCA(status.RetryAt); err != nil {
		return err
	}
	if status.Managed {
		return c.result(caller, name, e, c.renew(ctx, name))
	}
	if broken {
		if err := c.storage.purge(ctx, name, nil); err != nil {
			return c.result(caller, name, e, err)
		}
	}
	c.update(func() { e.issuing = true })
	err = c.config(name).ManageSync(ctx, []string{name})
	c.update(func() { e.issuing = false })
	if err == nil && !c.Status(name).Usable {
		err = errors.New("the issued certificate is not valid yet or any more; check the server's clock")
	}
	if !c.Status(name).Usable {
		c.evict(name) // an expired one that CertMagic loaded to renew it
	}
	return c.result(caller, name, e, err)
}

// Renew makes one attempt to renew the loaded certificate of a name if it is due. CertMagic does
// the same in the background; this is for an attempt right now.
func (c *Certificates) Renew(ctx context.Context, name string) error {
	caller := ctx
	status := c.Status(name)
	if !status.Managed {
		return &Error{msg: "no certificate is loaded for " + clean(name)}
	}
	ctx, e, end, err := c.begin(ctx, name)
	if err != nil {
		return safe(err, time.Now())
	}
	defer end()
	if err := waitForCA(c.Status(name).RetryAt); err != nil {
		return err
	}
	return c.result(caller, name, e, c.renew(ctx, name))
}

func (c *Certificates) renew(ctx context.Context, name string) error {
	cfg := c.config(name)
	old := c.loaded(name)
	if err := cfg.RenewCertSync(ctx, name, false); err != nil {
		return err
	}
	cert, err := cfg.CacheManagedCertificate(ctx, name)
	if err != nil {
		return err
	}
	var replaced []string
	for _, o := range old {
		if o.Hash() != cert.Hash() {
			replaced = append(replaced, o.Hash())
		}
	}
	c.cache.Remove(replaced)
	return nil
}

// result finishes an attempt: it records a retry time and explains a cancellation.
func (c *Certificates) result(caller context.Context, name string, e *entry, err error) error {
	if e.released.Err() != nil {
		c.evict(name)
		return ErrReleased
	}
	if err == nil {
		c.update(func() { e.retryAt = time.Time{} })
		return nil
	}
	if caller.Err() != nil {
		return &Error{msg: clean("requesting the certificate for " + name + " was interrupted: " + safe(err, time.Now()).Error()), err: caller.Err()}
	}
	err = safe(err, time.Now())
	if at, ok := RetryAt(err); ok && isCAError(err) {
		c.update(func() { e.retryAt = at })
	}
	return err
}

func isCAError(err error) bool {
	var p acme.Problem
	return errors.As(err, &p)
}

func waitForCA(at time.Time) error {
	if time.Now().Before(at) {
		return &Error{msg: "the certificate authority accepts the next attempt at " + at.UTC().Format(time.RFC3339), retryAt: at}
	}
	return nil
}

// Release takes a name out of use: its certificate is no longer served or renewed, and an attempt
// in progress is cancelled. The files stay until Purge.
func (c *Certificates) Release(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.names[name]; e != nil {
		e.release()
		delete(c.names, name)
	}
	c.evict(name)
}

// Purge deletes the certificate and key of a released name in both environments, after an order in
// progress has finished. The ACME account stays, and nothing is revoked. guard, if not nil, is called
// before each deletion, and its error stops the operation.
func (c *Certificates) Purge(ctx context.Context, name string, guard func(context.Context) error) error {
	if err := c.checkName(name); err != nil {
		return safe(err, time.Now())
	}
	unlock, err := c.ops.lock(ctx, name)
	if err != nil {
		return err
	}
	defer unlock()
	if c.inUse(name) {
		return ErrInUse
	}
	for _, s := range []*storage{c.storage, c.other} {
		if err := s.purge(ctx, name, guard); err != nil {
			return safe(err, time.Now())
		}
	}
	c.evict(name)
	return nil
}

// Stored lists the names with a stored certificate in either environment.
func (c *Certificates) Stored(ctx context.Context) ([]string, error) {
	var all []string
	for _, s := range []*storage{c.storage, c.other} {
		names, err := s.names(ctx)
		if err != nil {
			return nil, safe(err, time.Now())
		}
		all = append(all, names...)
	}
	slices.Sort(all)
	return slices.Compact(all), nil
}

// overdue is the share of its lifetime a certificate has left when its renewal counts as late.
// CertMagic starts at a third.
const overdue = 4

// Status describes a name's certificate from memory.
func (c *Certificates) Status(name string) Status {
	s := Status{Name: name}
	c.mu.RLock()
	e := c.names[name]
	if e != nil {
		s.RenewalError, s.RenewalFailedAt, s.RetryAt = e.renewalError, e.renewalFailedAt, e.retryAt
	}
	c.mu.RUnlock()
	if e == nil {
		return s
	}
	now := time.Now()
	cert, ok := newest(c.loaded(name), now)
	if !ok {
		return s
	}
	s.Managed, s.Usable = true, valid(cert, now)
	s.NotBefore, s.NotAfter = cert.Leaf.NotBefore, cert.Leaf.NotAfter
	if s.RenewalError == "" && s.NotAfter.Sub(now) < s.NotAfter.Sub(s.NotBefore)/overdue {
		s.RenewalError = "the renewal is overdue"
	}
	return s
}

// GetCertificate selects a certificate for a handshake, for use in a tls.Config. It only looks in
// memory, and fails for a client that names no host or one without a currently valid certificate.
func (c *Certificates) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := normalizeName(hello.ServerName)
	if host == "" {
		return nil, errors.New("the client sent no server name")
	}
	candidates := []string{host}
	if _, parent, ok := strings.Cut(host, "."); ok {
		candidates = append(candidates, "*."+parent)
	}
	now := time.Now()
	for _, name := range candidates {
		if !c.inUse(name) {
			continue
		}
		if cert, ok := newest(c.loaded(name), now); ok && valid(cert, now) {
			return &cert.Certificate, nil
		}
	}
	return nil, errors.New("no certificate for this server name")
}

// HTTPChallengeHandler answers the HTTP-01 challenges of orders in progress and passes every other
// request to next.
func (c *Certificates) HTTPChallengeHandler(next http.Handler) http.Handler {
	nop := zap.NewNop()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if certmagic.LooksLikeHTTPChallenge(r) {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			challenge, ok := certmagic.GetACMEChallenge(strings.ToLower(host))
			if ok && challenge.Type == acme.ChallengeTypeHTTP01 && certmagic.SolveHTTPChallenge(nop, w, r, challenge.Challenge) {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// event receives CertMagic's events. An error stops an order that is about to start.
func (c *Certificates) event(_ context.Context, kind string, data map[string]any) error {
	name, _ := data["identifier"].(string)
	c.mu.RLock()
	e := c.names[name]
	var issuing bool
	var retryAt time.Time
	if e != nil {
		issuing, retryAt = e.issuing, e.retryAt
	}
	c.mu.RUnlock()
	switch kind {
	case "cert_obtaining":
		if e == nil {
			c.evict(name)
			return ErrReleased
		}
		return waitForCA(retryAt)
	case "cert_failed":
		if e == nil || issuing {
			return nil
		}
		cause, _ := data["error"].(error)
		if cause == nil {
			cause = errors.New("unknown error")
		}
		now := time.Now()
		err := safe(cause, now)
		c.update(func() {
			e.renewalError, e.renewalFailedAt = err.Error(), now
			if at, ok := RetryAt(err); ok && isCAError(err) {
				e.retryAt = at
			}
		})
		c.onEvent(Event{Kind: EventRenewalFailed, Name: name, Err: err})
	case "cert_obtained":
		if e == nil {
			return nil
		}
		c.update(func() { e.renewalError, e.renewalFailedAt, e.retryAt = "", time.Time{}, time.Time{} })
		if !issuing {
			c.onEvent(Event{Kind: EventRenewed, Name: name})
		}
	}
	return nil
}

func (c *Certificates) update(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

func (c *Certificates) inUse(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.names[name] != nil
}

// evict removes a name's certificates from memory.
func (c *Certificates) evict(name string) {
	c.cache.RemoveManaged([]certmagic.SubjectIssuer{{Subject: name}})
}

// loaded returns the certificates in memory for exactly this name.
func (c *Certificates) loaded(name string) []certmagic.Certificate {
	return slices.DeleteFunc(c.cache.AllMatchingCertificates(name), func(cert certmagic.Certificate) bool {
		return cert.Leaf == nil || !slices.Contains(cert.Names, name)
	})
}

func valid(cert certmagic.Certificate, now time.Time) bool {
	return cert.Leaf != nil && !now.Before(cert.Leaf.NotBefore) && now.Before(cert.Leaf.NotAfter)
}

// newest prefers a valid certificate, then the one that expires last.
func newest(certs []certmagic.Certificate, now time.Time) (best certmagic.Certificate, ok bool) {
	for _, cert := range certs {
		v, bv := valid(cert, now), ok && valid(best, now)
		if !ok || v && !bv || v == bv && cert.Leaf.NotAfter.After(best.Leaf.NotAfter) {
			best, ok = cert, true
		}
	}
	return best, ok
}

// close stops the renewals and waits for orders in progress, which the stop cancels. It can be called
// again, for example with more time.
func (c *Certificates) close(ctx context.Context) error {
	c.stop.Do(func() { go func() { c.cache.Stop(); close(c.stopped) }() })
	select {
	case <-c.stopped:
	case <-ctx.Done():
		return fmt.Errorf("stopping certificate renewals: %w", ctx.Err())
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for c.storage.ordering() {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return fmt.Errorf("waiting for certificate orders: %w", ctx.Err())
		}
	}
	return nil
}
