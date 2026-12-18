// Package tlsprovider obtains certificates from Let's Encrypt and manages the DNS records they
// depend on at Porkbun. It carries out single operations on names it is given. Which names need a
// certificate, and when to try again after a failure, is decided by the caller.
//
// Certificates for individual names use HTTP-01, wildcards DNS-01. Nothing a client sends can start
// an order: certificates are requested only through Issue and the renewal of loaded ones.
package tlsprovider

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/caddyserver/certmagic"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// Options configure a Provider. All fields are required unless noted.
type Options struct {
	BaseDomain string // sites live below it
	Zone       string // the Porkbun zone, equal to or above the base domain
	Email      string // contact of the ACME account
	Staging    bool   // use Let's Encrypt staging, with its own storage

	APIKey, SecretAPIKey string // Porkbun credentials

	Dir        string       // holds one directory per environment; created if missing
	Lock       LockFunc     // held during each write below Dir
	HTTPListen string       // the address the server answers HTTP-01 challenges on
	Logger     *slog.Logger // optional
	OnEvent    func(Event)  // optional; must return quickly and not call the Provider's operations
	MaxOrders  int          // optional: orders in progress at once, including renewals; default 4

	Endpoints Endpoints // optional

	renewCheck time.Duration // how often due renewals are looked for; default: CertMagic's 10 minutes
}

// Endpoints point a Provider at local services in tests. The zero value is Let's Encrypt, Porkbun
// and the system's DNS resolver.
type Endpoints struct {
	ACMEDirectory string
	ACMERoots     *x509.CertPool // trusted for the connection to the ACME server
	Porkbun       string
	Resolver      *net.Resolver // looks up the zone's nameservers
	DNSPort       string        // port of those nameservers
}

// Provider holds the certificates and the DNS records of one server.
type Provider struct {
	DNS          *DNS
	Certificates *Certificates
}

const defaultMaxOrders = 4

// New creates a provider. It makes no network requests and loads no certificates, but it starts
// the renewal of those loaded later, so it has to be closed.
func New(o Options) (*Provider, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.MaxOrders == 0 {
		o.MaxOrders = defaultMaxOrders
	}
	environment, other := "production", "staging"
	ca := certmagic.LetsEncryptProductionCA
	if o.Staging {
		environment, other = other, environment
		ca = certmagic.LetsEncryptStagingCA
	}
	if o.Endpoints.ACMEDirectory != "" {
		ca = o.Endpoints.ACMEDirectory
	}
	dir := filepath.Join(o.Dir, environment)
	for _, d := range []string{o.Dir, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("creating the TLS directory: %w", err)
		}
		if err := os.Chmod(d, 0o700); err != nil { //nolint:gosec // G302: directories need the execute bit
			return nil, fmt.Errorf("restricting the TLS directory: %w", err)
		}
	}
	d := &DNS{
		api:  newPorkbun(o.Endpoints.Porkbun, o.Zone, o.APIKey, o.SecretAPIKey, o.Logger),
		base: o.BaseDomain,
	}
	solver := &dnsSolver{dns: d, resolver: o.Endpoints.Resolver, port: o.Endpoints.DNSPort, log: o.Logger}
	if solver.resolver == nil {
		solver.resolver = net.DefaultResolver
	}
	if solver.port == "" {
		solver.port = "53"
	}
	certs, err := newCertificates(o, ca, solver, newStorage(dir, o.Lock, o.MaxOrders), newStorage(filepath.Join(o.Dir, other), o.Lock, 1))
	if err != nil {
		return nil, err
	}
	return &Provider{DNS: d, Certificates: certs}, nil
}

// Close stops renewals and waits until orders in progress have removed their DNS records. Cancel
// running calls of Issue and Renew first. It can be called again.
func (p *Provider) Close(ctx context.Context) error { return p.Certificates.close(ctx) }

func (o *Options) validate() error {
	o.BaseDomain, o.Zone = normalizeName(o.BaseDomain), normalizeName(o.Zone)
	switch {
	case !repoconfig.ValidDomain(o.BaseDomain) || certmagic.SubjectIsInternal(o.BaseDomain):
		return fmt.Errorf("invalid base domain %q", o.BaseDomain)
	case !repoconfig.ValidDomain(o.Zone) || o.BaseDomain != o.Zone && !strings.HasSuffix(o.BaseDomain, "."+o.Zone):
		return fmt.Errorf("the DNS zone %q doesn't contain the base domain %q", o.Zone, o.BaseDomain)
	case o.Email == "":
		// CertMagic would ask for it on the terminal.
		return errors.New("an ACME contact email is required")
	case o.APIKey == "" || o.SecretAPIKey == "":
		return errors.New("both Porkbun API keys are required")
	case o.Dir == "" || o.Lock == nil:
		return errors.New("a TLS directory and its lock are required")
	case o.MaxOrders < 0:
		return errors.New("the number of orders can't be negative")
	}
	return nil
}

// listenAddress splits the HTTP listener's address for CertMagic.
func listenAddress(addr string) (host string, port int, err error) {
	host, p, err := net.SplitHostPort(addr)
	if err == nil {
		port, err = strconv.Atoi(p)
	}
	if err == nil && (port < 1 || port > 65535) {
		err = errors.New("the port must be known")
	}
	if err != nil {
		return "", 0, fmt.Errorf("HTTP listener %q: %w", addr, err)
	}
	return host, port, nil
}

// Kinds of events.
const (
	// EventRenewed is sent just before the new certificate replaces the old one.
	EventRenewed       = "renewed"
	EventRenewalFailed = "renewal_failed"
)

// Event reports the result of a renewal, which happens in the background.
type Event struct {
	Kind string
	Name string
	Err  error // set for EventRenewalFailed
}

// Status describes the certificate loaded for a name.
type Status struct {
	Name string
	// Usable means the server can complete handshakes for the name right now.
	Usable bool
	// Managed means a certificate is loaded and CertMagic renews it, even if it has expired.
	Managed             bool
	NotBefore, NotAfter time.Time
	// RenewalError describes renewal trouble, and is empty without any.
	RenewalError    string
	RenewalFailedAt time.Time
	// RetryAt is when the certificate authority accepts another attempt, if it named a time.
	RetryAt time.Time
}
