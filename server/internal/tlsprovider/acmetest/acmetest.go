// Package acmetest runs everything the TLS provider talks to on the loopback interface: an ACME
// server (Pebble), Porkbun's DNS API, the zone's authoritative nameservers with the wildcard rules
// of RFC 4592, and a caching resolver in front of them. Tests need no credentials and no network.
package acmetest

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letsencrypt/pebble/v2/ca"
	"github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"

	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

// Porkbun credentials the fake API accepts.
const (
	APIKey       = "pk1_acmetest_key"    //nolint:gosec // G101: accepted by the fake only
	SecretAPIKey = "sk1_acmetest_secret" //nolint:gosec // G101: accepted by the fake only
)

// Options change the environment's defaults.
type Options struct {
	// Validity of issued certificates, in whole seconds. Default: 90 days.
	Validity time.Duration
}

// Env is a running environment. The zone starts with an address record at its apex and the
// operator's wildcard "*.<zone>", like an installation whose base domain is the zone.
type Env struct {
	Zone    string
	Porkbun *Porkbun
	DNS     *Nameservers
	// HTTP is bound to the address the ACME server sends HTTP-01 requests to. The test serves the
	// application on it and passes its address to the provider.
	HTTP net.Listener
	// Roots trust the certificates the ACME server issues.
	Roots *x509.CertPool

	acme     *httptest.Server
	manage   http.Handler
	resolver *resolver

	mu     sync.Mutex
	orders []Order
	refuse []problem
}

// Order is a request for a new order the ACME server received.
type Order struct {
	Names    []string
	Replaces string // the certificate it renews (RFC 9773), empty if not stated
	Refused  bool
}

type problem struct {
	status int
	body   []byte
}

var pebbleEnv = sync.OnceFunc(func() {
	for k, v := range map[string]string{
		"PEBBLE_VA_NOSLEEP": "1", "PEBBLE_WFE_NONCEREJECT": "0", "PEBBLE_AUTHZREUSE": "0",
	} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
})

// New starts an environment for a DNS zone. It stops with the test.
func New(t testing.TB, zone string, opts ...Options) *Env {
	t.Helper()
	pebbleEnv()
	validity := 90 * 24 * time.Hour
	for _, o := range opts {
		if o.Validity != 0 {
			validity = o.Validity
		}
	}
	e := &Env{Zone: zone, HTTP: listenTCP(t, "127.0.0.1:0")}
	e.Porkbun = newPorkbun(t, zone)
	e.Porkbun.Add(zone, "A", "127.0.0.1")
	e.Porkbun.Add("*."+zone, "CNAME", zone)
	e.DNS = newNameservers(t, e.Porkbun)
	e.resolver = newResolver(t, e.DNS, true)
	// The certificate authority resolves without the caches of this machine's network.
	authority := newResolver(t, e.DNS, false)

	quiet := log.New(io.Discard, "", 0)
	store := db.NewMemoryStore()
	authorityCA := ca.New(quiet, store, "", "ecdsa", 0, 1, map[string]ca.Profile{
		"default": {Description: "test", ValidityPeriod: uint64(validity / time.Second)},
	})
	validation := va.New(quiet, e.HTTP.Addr().(*net.TCPAddr).Port, 1, true, authority.addr, store)
	front := wfe.New(quiet, store, validation, authorityCA, []string{"acmetest"}, true, false, 1, 1)
	e.manage = front.ManagementHandler()
	e.acme = httptest.NewTLSServer(e.observe(front.Handler()))
	t.Cleanup(e.acme.Close)

	res := httptest.NewRecorder()
	e.manage.ServeHTTP(res, httptest.NewRequestWithContext(t.Context(), http.MethodGet, wfe.RootCertPath+"0", nil))
	e.Roots = x509.NewCertPool()
	if !e.Roots.AppendCertsFromPEM(res.Body.Bytes()) {
		t.Fatalf("reading the ACME server's root certificate: %d %s", res.Code, res.Body)
	}
	return e
}

// Endpoints point a provider at the environment.
func (e *Env) Endpoints() tlsprovider.Endpoints {
	roots := x509.NewCertPool()
	roots.AddCert(e.acme.Certificate())
	return tlsprovider.Endpoints{
		ACMEDirectory: e.acme.URL + wfe.DirectoryPath, ACMERoots: roots, Porkbun: e.Porkbun.URL,
		Resolver: e.Resolver(), DNSPort: e.DNS.Port,
	}
}

// ResolverAddr is the address of the caching resolver.
func (e *Env) ResolverAddr() string { return e.resolver.addr }

// Resolver returns a client of the caching resolver.
func (e *Env) Resolver() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, e.resolver.addr)
	}}
}

// Orders returns the new orders received so far.
func (e *Env) Orders() []Order {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.orders)
}

// RefuseOrder makes the ACME server refuse the next new order with an error of the given type,
// such as "rateLimited".
func (e *Env) RefuseOrder(status int, kind, detail string) {
	body, err := json.Marshal(map[string]any{"type": "urn:ietf:params:acme:error:" + kind, "detail": detail, "status": status})
	if err != nil {
		panic(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refuse = append(e.refuse, problem{status, body})
}

// observe records new orders and refuses them if asked to.
func (e *Env) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/order-plz") {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		order := decodeOrder(body)
		e.mu.Lock()
		var refusal *problem
		if len(e.refuse) > 0 {
			refusal, e.refuse = &e.refuse[0], e.refuse[1:]
			order.Refused = true
		}
		e.orders = append(e.orders, order)
		e.mu.Unlock()
		if refusal == nil {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(refusal.status)
		_, _ = w.Write(refusal.body)
	})
}

func decodeOrder(body []byte) Order {
	var jws struct{ Payload string }
	var payload struct {
		Identifiers []struct{ Value string }
		Replaces    string
	}
	if json.Unmarshal(body, &jws) == nil {
		if raw, err := base64.RawURLEncoding.DecodeString(jws.Payload); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
	}
	o := Order{Replaces: payload.Replaces}
	for _, id := range payload.Identifiers {
		o.Names = append(o.Names, id.Value)
	}
	return o
}

func listenTCP(t testing.TB, addr string) net.Listener {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func (o Order) String() string {
	return fmt.Sprintf("%v replaces=%q refused=%t", o.Names, o.Replaces, o.Refused)
}
