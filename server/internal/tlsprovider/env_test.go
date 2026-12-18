package tlsprovider_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"

	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider/acmetest"
)

const zone = "example.test"

// fixture is an environment with one provider. At the end of the test it verifies that the provider
// changed only records it may change, and logged no secrets.
type fixture struct {
	*acmetest.Env
	t    *testing.T
	base string
	dir  string
	log  *lockedBuffer
	p    *tlsprovider.Provider

	untouched []string // the operator's records

	mu     sync.Mutex
	events []tlsprovider.Event
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func setup(t *testing.T, opts ...acmetest.Options) *fixture { return setupBase(t, zone, opts...) }

func setupBase(t *testing.T, base string, opts ...acmetest.Options) *fixture {
	t.Helper()
	f := &fixture{Env: acmetest.New(t, zone, opts...), t: t, base: base, dir: filepath.Join(t.TempDir(), "tls"), log: &lockedBuffer{}}
	if base != zone {
		f.Porkbun.Add(base, "A", "127.0.0.1")
		f.Porkbun.Add("*."+base, "CNAME", base)
	}
	f.p = f.start(f.options())
	go func() {
		s := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.provider().Certificates.HTTPChallengeHandler(http.NotFoundHandler()).ServeHTTP(w, r)
		})}
		_ = s.Serve(f.HTTP)
	}()
	f.untouched = operatorRecords(f.Porkbun.Records(), base)
	t.Cleanup(func() {
		f.checkWrites()
		if now := operatorRecords(f.Porkbun.Records(), base); !slices.Equal(now, f.untouched) {
			t.Errorf("records of the operator changed from %v to %v", f.untouched, now)
		}
		logged := f.log.String()
		if t.Failed() {
			t.Logf("events: %v\norders: %v\nlog:\n%s", f.seen(), f.Orders(), logged)
		}
		for _, secret := range []string{acmetest.APIKey, acmetest.SecretAPIKey, "PRIVATE KEY"} {
			if strings.Contains(logged, secret) {
				t.Errorf("the log contains %q:\n%s", secret, logged)
			}
		}
	})
	return f
}

// operatorRecords are the apex and wildcard records every installation has.
func operatorRecords(records []string, base string) []string {
	return slices.DeleteFunc(records, func(r string) bool {
		name := strings.Fields(r)[1]
		return name != zone && name != "*."+zone && name != base && name != "*."+base
	})
}

func (f *fixture) options() tlsprovider.Options {
	return tlsprovider.Options{
		BaseDomain: f.base, Zone: zone, Email: "operator@example.test",
		APIKey: acmetest.APIKey, SecretAPIKey: acmetest.SecretAPIKey,
		Dir: f.dir, Lock: noLock, HTTPListen: f.HTTP.Addr().String(),
		Logger:    slog.New(slog.NewTextHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Endpoints: f.Endpoints(),
		OnEvent: func(e tlsprovider.Event) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.events = append(f.events, e)
		},
	}
}

func noLock(context.Context, bool) (func(), error) { return func() {}, nil }

func (f *fixture) start(o tlsprovider.Options) *tlsprovider.Provider {
	f.t.Helper()
	p, err := tlsprovider.New(o)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { f.stop(p) })
	return p
}

func (f *fixture) stop(p *tlsprovider.Provider) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := p.Close(ctx); err != nil {
		f.t.Error(err)
	}
}

// restart replaces the provider like a restart of the server.
func (f *fixture) restart(o tlsprovider.Options) {
	f.t.Helper()
	f.stop(f.p)
	p := f.start(o)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.p = p
}

func (f *fixture) provider() *tlsprovider.Provider {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.p
}

func (f *fixture) seen() []tlsprovider.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

// checkWrites fails for any write outside the names and types the provider manages.
func (f *fixture) checkWrites() {
	f.t.Helper()
	label := `[a-z0-9-]+\.` + regexp.QuoteMeta(f.base)
	allowed := regexp.MustCompile(`^(` +
		`create CNAME (\*\.)?` + label + ` ` + regexp.QuoteMeta(f.base) +
		`|delete (A|AAAA|CNAME) (\*\.)?` + label + ` \S+` +
		`|create TXT _acme-challenge\.(` + label + `|` + regexp.QuoteMeta(f.base) + `) [\w-]{43}` +
		`|deleteByNameType TXT _acme-challenge\.(` + label + `|` + regexp.QuoteMeta(f.base) + `)` +
		`)$`)
	for _, c := range f.Porkbun.Writes() {
		if !allowed.MatchString(c) {
			f.t.Errorf("the provider may not %s", c)
		}
	}
}

// calls returns the recorded API calls with the challenge values replaced, and forgets them.
func (f *fixture) calls() []string {
	f.t.Helper()
	f.checkWrites()
	calls := f.Porkbun.Calls()
	f.Porkbun.Reset()
	for i, c := range calls {
		calls[i] = regexp.MustCompile(` [\w-]{43}$`).ReplaceAllString(c, " *")
	}
	return calls
}

func (f *fixture) wantCalls(want ...string) {
	f.t.Helper()
	if got := f.calls(); !slices.Equal(got, want) {
		f.t.Errorf("API calls:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// ensure provisions a project's CNAMEs and forgets the calls.
func (f *fixture) ensure(label string) {
	f.t.Helper()
	if err := f.p.DNS.Ensure(f.ctx(), label, nil); err != nil {
		f.t.Fatal(err)
	}
	f.calls()
}

func (f *fixture) issue(name string) {
	f.t.Helper()
	if err := f.p.Certificates.Issue(f.ctx(), name); err != nil {
		f.t.Fatalf("issuing %s: %v\n%s", name, err, f.log)
	}
}

func (f *fixture) load(name string) tlsprovider.Status {
	f.t.Helper()
	s, err := f.p.Certificates.Load(f.ctx(), name)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) ctx() context.Context {
	ctx, cancel := context.WithTimeout(f.t.Context(), 60*time.Second)
	f.t.Cleanup(cancel)
	return ctx
}

var labels atomic.Int64

// renewing provisions a project for a test of background renewals. CertMagic schedules those per
// name for the whole process, so tests must not share one.
func (f *fixture) renewing() (label, wildcard string) {
	f.t.Helper()
	label = fmt.Sprintf("renewing-%d", labels.Add(1))
	f.ensure(label)
	return label, "*." + label + "." + f.base
}

func (f *fixture) txt() []string {
	return slices.DeleteFunc(f.Porkbun.Records(), func(r string) bool { return !strings.HasPrefix(r, "TXT ") })
}

// handshake connects to host with the provider's certificates and returns the served one.
func (f *fixture) handshake(host string) (*x509.Certificate, error) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		_ = tls.Server(server, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: f.p.Certificates.GetCertificate}).HandshakeContext(f.t.Context())
	}()
	c := tls.Client(client, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: f.Roots})
	if err := c.HandshakeContext(f.t.Context()); err != nil {
		return nil, err
	}
	return c.ConnectionState().PeerCertificates[0], nil
}

func (f *fixture) wantServed(host string, names ...string) {
	f.t.Helper()
	cert, err := f.handshake(host)
	if err != nil {
		f.t.Errorf("handshake for %s: %v", host, err)
		return
	}
	if !slices.Equal(cert.DNSNames, names) {
		f.t.Errorf("%s is served with a certificate for %v, want %v", host, cert.DNSNames, names)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !f(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting: %s", what)
		}
	}
}

// siteDir is where the certificate for name is stored.
func (f *fixture) siteDir(environment, name string) string {
	issuer := (&certmagic.ACMEIssuer{CA: f.Endpoints().ACMEDirectory}).IssuerKey()
	return filepath.Join(f.dir, environment, filepath.FromSlash(certmagic.StorageKeys.CertsSitePrefix(issuer, name)))
}

// plant stores a certificate for names as the one for name.
func (f *fixture) plant(environment, name string, notBefore, notAfter time.Time, names ...string) {
	f.t.Helper()
	if len(names) == 0 {
		names = []string{name}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		f.t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: serial, DNSNames: names, NotBefore: notBefore, NotAfter: notAfter,
	}, &x509.Certificate{Subject: pkix.Name{CommonName: "planted"}}, key.Public(), key)
	if err != nil {
		f.t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		f.t.Fatal(err)
	}
	dir := f.siteDir(environment, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	for ext, content := range map[string][]byte{
		".crt":  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		".key":  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}),
		".json": fmt.Appendf(nil, `{"sans":[%q]}`, name),
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(dir)+ext), content, 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
}

// day is a convenient unit for validity periods.
const day = 24 * time.Hour

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
