package server_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/server"
)

// fakeCerts stands in for the certificate service with self-signed certificates. It records what
// requests could wrongly trigger.
type fakeCerts struct {
	mu      sync.Mutex
	certs   map[string]*tls.Certificate // certificate name → certificate
	calls   []string                    // calls that start work
	running chan struct{}
	stopped chan struct{}
}

func newFakeCerts(t *testing.T, names ...string) *fakeCerts {
	t.Helper()
	f := &fakeCerts{certs: map[string]*tls.Certificate{}, running: make(chan struct{}), stopped: make(chan struct{})}
	for _, name := range names {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		f.certs[name] = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	}
	return f
}

func (f *fakeCerts) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeCerts) started() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeCerts) remove(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.certs, name)
}

func (f *fakeCerts) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, parent, _ := strings.Cut(hello.ServerName, ".")
	for _, name := range []string{hello.ServerName, "*." + parent} {
		if c := f.certs[name]; c != nil {
			return c, nil
		}
	}
	return nil, errors.New("no certificate")
}

func (f *fakeCerts) HTTPChallengeHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/acme-challenge/token" {
			_, _ = io.WriteString(w, "key-authorization")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (f *fakeCerts) Status(name string) apitypes.TLSStatus {
	if f.Ready(name) {
		return apitypes.TLSStatus{Hostname: name, State: apitypes.TLSReady}
	}
	return apitypes.TLSStatus{Hostname: name, State: apitypes.TLSFailed, LastError: "provider unavailable"}
}

func (f *fakeCerts) Inventory() apitypes.TLSInventory {
	return apitypes.TLSInventory{Certificates: []apitypes.TLSStatus{f.Status("pages.test"), f.Status("*.pages.test")}}
}

func (f *fakeCerts) Retry(name string) (apitypes.TLSStatus, error) {
	f.record("retry " + name)
	return f.Status(name), nil
}

func (f *fakeCerts) Ready(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.certs[name] != nil
}

func (f *fakeCerts) Changed() { f.record("changed") }

func (f *fakeCerts) CheckProject(_ context.Context, label string) error {
	f.record("check " + label)
	return nil
}

func (f *fakeCerts) WaitProject(_ context.Context, label string, _ bool, _ func(stage, message string)) error {
	f.record("wait " + label)
	return nil
}

func (f *fakeCerts) Load(context.Context) error { return nil }

func (f *fakeCerts) Close(context.Context) error { return nil }

func (f *fakeCerts) Run(ctx context.Context) {
	close(f.running)
	<-ctx.Done()
	close(f.stopped)
}

// managed is a running server with managed TLS on real sockets.
type managed struct {
	t                     *testing.T
	tls                   *fakeCerts
	http, https, internal string // addresses
	stop                  func() error
}

func newManaged(t *testing.T, certs ...string) *managed {
	t.Helper()
	return newManagedWithTLS(t, "", certs...)
}

func newManagedWithTLS(t *testing.T, settings string, certs ...string) *managed {
	t.Helper()
	cfg, err := config.Parse(fmt.Appendf(nil, `
public_url: https://pages.test
base_domain: pages.test
data_dir: %s
tls:
  %s
  email: admin@example.com
  porkbun: {zone: pages.test, api_key: pk1_test, secret_api_key: sk1_test}
`, t.TempDir(), settings))
	if err != nil {
		t.Fatal(err)
	}
	m := &managed{t: t, tls: newFakeCerts(t, certs...)}
	srv, err := server.New(context.Background(), cfg, slog.New(slog.DiscardHandler), server.Options{TLS: m.tls})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	listen := func(addr *string) net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		*addr = l.Addr().String()
		return l
	}
	l := server.Listeners{HTTP: listen(&m.http), HTTPS: listen(&m.https), Internal: listen(&m.internal)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, l) }()
	m.stop = sync.OnceValue(func() error { cancel(); return <-done })
	t.Cleanup(func() { _ = m.stop() })
	select {
	case <-m.tls.running:
	case err := <-done:
		done <- err
		t.Fatalf("starting managed server: %v", err)
	}
	return m
}

// client connects to addr whatever the URL's host, trusting the fake certificates.
func (m *managed) client(addr string, http2 bool) *http.Client {
	roots := x509.NewCertPool()
	m.tls.mu.Lock()
	for _, c := range m.tls.certs {
		roots.AddCert(c.Leaf)
	}
	m.tls.mu.Unlock()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: http2, DisableCompression: true,
	}
	m.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (m *managed) get(c *http.Client, url string, hdr ...string) (*http.Response, []byte) {
	m.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			req.Host = hdr[i+1]
		}
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		m.t.Fatalf("%s: %v", url, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		m.t.Fatalf("%s: %v", url, err)
	}
	return resp, b
}

func TestManagedHTTP3Disabled(t *testing.T) {
	m := newManagedWithTLS(t, "http3: false", "pages.test")
	resp, _ := m.get(m.client(m.https, true), "https://pages.test/healthz")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Alt-Svc") != "" {
		t.Fatalf("unexpected HTTPS response: %s %v", resp.Status, resp.Header)
	}
	udp, err := net.ListenPacket("udp", m.https)
	if err != nil {
		t.Fatal(err)
	}
	_ = udp.Close()
}

func TestManagedHTTP3(t *testing.T) {
	m := newManaged(t, "pages.test", "*.pages.test", "custom.example")
	roots := x509.NewCertPool()
	for _, cert := range m.tls.certs {
		roots.AddCert(cert.Leaf)
	}
	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots},
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return quic.DialAddr(ctx, m.https, tc, qc)
		},
	}
	defer tr.Close()
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for url, want := range map[string]int{
		"https://pages.test/healthz":  http.StatusOK,
		"https://unknown.pages.test/": http.StatusNotFound,
		"https://custom.example/":     http.StatusNotFound,
	} {
		resp, body := m.get(c, url)
		if resp.ProtoMajor != 3 || resp.StatusCode != want {
			t.Errorf("%s: %s %d %q", url, resp.Proto, resp.StatusCode, body)
		}
	}
	if err := m.stop(); err != nil {
		t.Fatal(err)
	}
}

func TestManagedHTTPS(t *testing.T) {
	m := newManaged(t, "pages.test", "*.pages.test")
	for _, tt := range []struct {
		http2 bool
		proto string
	}{{true, "HTTP/2.0"}, {false, "HTTP/1.1"}} {
		c := m.client(m.https, tt.http2)
		if resp, body := m.get(c, "https://pages.test/healthz"); resp.StatusCode != http.StatusOK || resp.Proto != tt.proto || !strings.Contains(resp.Header.Get("Alt-Svc"), `h3=":443"`) {
			t.Errorf("API: %s %d %q, want %s", resp.Proto, resp.StatusCode, body, tt.proto)
		}
		// The wildcard covers names that don't exist. They get the generic 404.
		if resp, body := m.get(c, "https://nope.pages.test/"); resp.StatusCode != http.StatusNotFound || !bytes.Contains(body, []byte("There's nothing here")) {
			t.Errorf("unknown project: %d %q", resp.StatusCode, body)
		}
		// A covered connection doesn't open the API to other hosts, unlike local HTTP.
		for _, host := range []string{"127.0.0.1", "localhost", "evil.com"} {
			if resp, body := m.get(c, "https://nope.pages.test/api/v1/server", "Host", host); resp.StatusCode != http.StatusNotFound {
				t.Errorf("Host %s: %d %q", host, resp.StatusCode, body)
			}
		}
	}
	for _, name := range []string{"evil.com", "pr-1.docs.pages.test", "docs.tool.com", ""} {
		conn, err := tls.Dial("tcp", m.https, &tls.Config{ServerName: name, InsecureSkipVerify: true})
		if err == nil {
			_ = conn.Close()
			t.Errorf("handshake for %q succeeded", name)
		}
	}
	if _, err := tls.Dial("tcp", m.https, &tls.Config{ServerName: "pages.test", InsecureSkipVerify: true, MaxVersion: tls.VersionTLS11}); err == nil {
		t.Error("TLS 1.1 handshake succeeded")
	}
	if calls := m.tls.started(); len(calls) != 0 {
		t.Errorf("requests started certificate work: %v", calls)
	}
}

func TestPlainHTTPOnlyRedirects(t *testing.T) {
	m := newManaged(t, "pages.test", "*.pages.test")
	c := m.client(m.http, false)
	if resp, body := m.get(c, "http://docs.tool.com/.well-known/acme-challenge/token"); resp.StatusCode != http.StatusOK || string(body) != "key-authorization" {
		t.Errorf("challenge: %d %q", resp.StatusCode, body)
	}
	if resp, _ := m.get(c, "http://pages.test/api/v1/server?x=1"); resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != "https://pages.test/api/v1/server?x=1" {
		t.Errorf("base domain: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, host := range []string{m.http, "localhost", "forge-pages:8080", "203.0.113.10", "nope.pages.test", "evil.com"} {
		for _, path := range []string{"/", "/healthz", "/api/v1/server", "/tls/status"} {
			if resp, body := m.get(c, "http://"+m.http+path, "Host", host); resp.StatusCode != http.StatusNotFound {
				t.Errorf("%s%s: %d %q", host, path, resp.StatusCode, body)
			}
		}
	}
}

func TestPrivateDiagnosticsWithoutAPICertificate(t *testing.T) {
	m := newManaged(t, "pages.test", "*.pages.test")
	api, site := m.client(m.https, true), m.client(m.https, true)
	m.tls.remove("pages.test")
	if _, err := api.Get("https://pages.test/healthz"); err == nil {
		t.Fatal("the API answered without a certificate")
	}
	if resp, _ := m.get(site, "https://nope.pages.test/"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("covered host: %d", resp.StatusCode)
	}
	internal := m.client(m.internal, false)
	if resp, body := m.get(internal, "http://localhost/healthz"); resp.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Fatalf("liveness: %d %q", resp.StatusCode, body)
	}
	resp, body := m.get(internal, "http://localhost/tls/status")
	var inv apitypes.TLSInventory
	if err := json.Unmarshal(body, &inv); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d %q %v", resp.StatusCode, body, err)
	}
	if len(inv.Certificates) != 2 || inv.Certificates[0].State != apitypes.TLSFailed || inv.Certificates[1].State != apitypes.TLSReady {
		t.Fatalf("status: %+v", inv)
	}
	// Diagnostics aren't served publicly.
	if resp, body := m.get(site, "https://nope.pages.test/tls/status", "Host", "pages.test"); resp.StatusCode == http.StatusOK && bytes.Contains(body, []byte("certificates")) {
		t.Fatalf("public diagnostics: %q", body)
	}
}

func TestShutdownStopsTheCertificateWorker(t *testing.T) {
	m := newManaged(t, "pages.test")
	if err := m.stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.tls.stopped:
	default:
		t.Fatal("Serve returned before the certificate worker stopped")
	}
	for _, addr := range []string{m.http, m.https, m.internal} {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			_ = c.Close()
			t.Errorf("%s still accepts connections", addr)
		}
	}
}

// A real client decodes what passed through every wrapper of the public handler.
func TestLocalHTTPCompressesSites(t *testing.T) {
	e := newEnv(t, "")
	e.enable(e.mustLogin("alice", ""), "fakeforge/acme")
	page := strings.Repeat("compress me ", 2000)
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": page})
	req, _ := http.NewRequest(http.MethodGet, e.url, nil)
	req.Host = docs
	req.Header.Set("Accept-Encoding", "zstd")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	zr, err := zstd.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if b, err := io.ReadAll(zr); err != nil || string(b) != page || resp.Header.Get("Content-Encoding") != "zstd" {
		t.Fatalf("got %d bytes, %v, headers %v", len(b), err, resp.Header)
	}
}

func (f *fakeCerts) ProjectReady(context.Context, string, bool) bool { return true }
