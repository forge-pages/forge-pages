package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/cli"
	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/server"
)

// clock is a controllable time source: real time, or the time it was frozen at, plus an offset.
type clock struct {
	mu     sync.Mutex
	frozen time.Time
	offset time.Duration
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.frozen.IsZero() {
		return c.frozen.Add(c.offset)
	}
	return time.Now().Add(c.offset)
}

// Freeze stops real time from passing, so per-second limits don't depend on how fast the test runs.
func (c *clock) Freeze() {
	c.mu.Lock()
	c.frozen = time.Now()
	c.mu.Unlock()
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.offset += d
	c.mu.Unlock()
}

// fakeDNS answers domain verification lookups.
type fakeDNS struct {
	mu    sync.Mutex
	cname map[string]string
	txt   map[string][]string
	ips   map[string][]string
}

func (d *fakeDNS) LookupCNAME(_ context.Context, host string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cname[host]; ok {
		return c + ".", nil
	}
	return "", &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (d *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.txt[name]; ok {
		return t, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (d *fakeDNS) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []net.IPAddr
	for _, s := range d.ips[host] {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

func (d *fakeDNS) setCNAME(host, target string) {
	d.mu.Lock()
	d.cname[host] = target
	d.mu.Unlock()
}

func (d *fakeDNS) setTXT(name string, values ...string) {
	d.mu.Lock()
	d.txt[name] = values
	d.mu.Unlock()
}

func (d *fakeDNS) clear(host string) {
	d.mu.Lock()
	delete(d.cname, host)
	delete(d.txt, "_forge-pages."+host)
	delete(d.ips, host)
	d.mu.Unlock()
}

type swap struct{ h http.Handler }

func (s *swap) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.h.ServeHTTP(w, r) }

// env is a running forge-pages server wired to an in-process fake forge.
type env struct {
	t     *testing.T
	ff    *fakeforge.Server
	ffURL string
	// forge serves the fake forge; tests may wrap it to simulate outages.
	forge *swap
	// public serves the server's public handler; fixtures may route some requests elsewhere.
	public *swap
	srv    *server.Server
	url    string // public_url (the API)
	port   string
	cfg    *config.Server
	clock  *clock
	dns    *fakeDNS
}

func newEnv(t *testing.T, extraYAML string) *env {
	t.Helper()
	ffSwap, gpSwap := &swap{}, &swap{}
	ffTS := httptest.NewServer(ffSwap)
	t.Cleanup(ffTS.Close)
	ff, err := fakeforge.New(ffTS.URL, fakeforge.DefaultState())
	if err != nil {
		t.Fatal(err)
	}
	ff.DeviceInterval = 1
	ffSwap.h = ff
	gpTS := httptest.NewServer(gpSwap)
	t.Cleanup(gpTS.Close)

	yml := fmt.Sprintf(`
public_url: %s
base_domain: pages.localhost
data_dir: %s
encryption_key: MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=
forges:
  - host: fakeforge
    type: fake
    url: %s
    oauth:
      client_id: forge-pages-test
      client_secret: test-secret
domains:
  server_addresses: [203.0.113.10]
  detach_after: 2d
%s`, gpTS.URL, t.TempDir(), ffTS.URL, extraYAML)
	cfg, err := config.Parse([]byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t: t, ff: ff, ffURL: ffTS.URL, forge: ffSwap, cfg: cfg, url: gpTS.URL, clock: &clock{},
		dns: &fakeDNS{cname: map[string]string{}, txt: map[string][]string{}, ips: map[string][]string{}},
	}
	ff.Now = e.clock.Now
	_, e.port, _ = net.SplitHostPort(strings.TrimPrefix(gpTS.URL, "http://"))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	srv, err := server.New(context.Background(), cfg, log, server.Options{Resolver: e.dns, Now: e.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	e.srv = srv
	gpSwap.h = srv.Public
	e.public = gpSwap
	return e
}

// apiError is the decoded error of a failed API call.
type apiError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func (e *apiError) Error() string { return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message) }

// call sends a JSON API request and decodes the response into out (when non-nil).
func (e *env) call(method, path, token string, in, out any) *apiError {
	e.t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.url+path, body)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return e.send(req, out)
}

func (e *env) send(req *http.Request, out any) *apiError {
	e.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		var w struct {
			Error *apiError `json:"error"`
		}
		if json.Unmarshal(raw, &w) != nil || w.Error == nil {
			e.t.Fatalf("%s %s: HTTP %d with a non-JSON error: %s", req.Method, req.URL.Path, resp.StatusCode, raw)
		}
		w.Error.Status = resp.StatusCode
		return w.Error
	}
	if out != nil {
		if reflect.TypeOf(out).Elem().Kind() == reflect.Slice && req.URL.Path != "/api/v1/forges" {
			var p struct {
				Items       json.RawMessage
				Page, Total int
				Size        int `json:"page_size"`
			}
			if err := json.Unmarshal(raw, &p); err != nil || p.Page != 1 || p.Size != 25 || p.Items == nil || p.Total > p.Size {
				e.t.Fatalf("expected one complete page for %s: %s", req.URL.Path, raw)
			}
			raw = p.Items
		}
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: decoding %s: %v", req.Method, req.URL.Path, raw, err)
		}
	}
	return nil
}

// must fails the test on an API error.
func (e *env) must(err *apiError) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// wantErr asserts an API error code.
func (e *env) wantErr(err *apiError, status int, code string) {
	e.t.Helper()
	if err == nil {
		e.t.Fatalf("want %d %s, got success", status, code)
	}
	if err.Status != status || err.Code != code {
		e.t.Fatalf("want %d %s, got %v", status, code, err)
	}
}

// login runs the device flow for a fake-forge user and returns the session token.
func (e *env) login(user, invite string) (string, *apiError) {
	e.t.Helper()
	return e.loginAs(user, invite, "")
}

func (e *env) loginAs(user, invite, linkSession string) (string, *apiError) {
	e.t.Helper()
	var start struct {
		RequestID string `json:"request_id"`
		Mode      string `json:"mode"`
		UserCode  string `json:"user_code"`
	}
	if err := e.call("POST", "/api/v1/auth/device", linkSession, map[string]string{"forge": "fakeforge", "invite": invite}, &start); err != nil {
		return "", err
	}
	if start.Mode != "device" {
		e.t.Fatalf("want device mode, got %q", start.Mode)
	}
	if err := e.ff.ApproveDevice(start.UserCode, user); err != nil {
		e.t.Fatal(err)
	}
	for range 5 {
		e.clock.Advance(2 * time.Second) // past the poll interval, without sleeping
		var res struct {
			Status       string `json:"status"`
			SessionToken string `json:"session_token"`
		}
		if err := e.call("POST", "/api/v1/auth/poll", "", map[string]string{"request_id": start.RequestID}, &res); err != nil {
			return "", err
		}
		if res.Status == "done" {
			return res.SessionToken, nil
		}
	}
	e.t.Fatal("login did not complete")
	return "", nil
}

func (e *env) mustLogin(user, invite string) string {
	e.t.Helper()
	tok, err := e.login(user, invite)
	e.must(err)
	return tok
}

// mint returns a CI identity token for a fake-forge repo and ref.
func (e *env) mint(repo, ref string, opts ...func(*fakeforge.MintOptions)) string {
	e.t.Helper()
	o := fakeforge.MintOptions{Repo: repo, Ref: ref, Audience: e.cfg.OIDC.Audience, SHA: strings.Repeat("a", 40)}
	for _, f := range opts {
		f(&o)
	}
	tok, err := e.ff.Mint(o)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// site is a set of files to deploy.
type site map[string]string

func (e *env) deploy(token string, req apitypes.DeployRequest, files site) (*apitypes.DeployResult, *apiError) {
	e.t.Helper()
	var res apitypes.DeployResult
	if err := e.send(e.deployRequest(token, req, files), &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (e *env) deployRequest(token string, req apitypes.DeployRequest, files site) *http.Request {
	e.t.Helper()
	if req.Target == "" {
		req.Target = apitypes.DeployTargetAuto
	}
	dir := e.t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mh := textproto.MIMEHeader{}
	mh.Set("Content-Disposition", `form-data; name="meta"`)
	mh.Set("Content-Type", "application/json")
	w, _ := mw.CreatePart(mh)
	_ = json.NewEncoder(w).Encode(req)
	ah := textproto.MIMEHeader{}
	ah.Set("Content-Disposition", `form-data; name="archive"; filename="site.tar.gz"`)
	w, _ = mw.CreatePart(ah)
	if err := cli.WriteArchive(w, dir); err != nil {
		e.t.Fatal(err)
	}
	_ = mw.Close()
	hr, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/deployments", &buf)
	hr.Header.Set("Content-Type", mw.FormDataContentType())
	hr.Header.Set("Authorization", "Bearer "+token)
	return hr
}

func (e *env) mustDeploy(token string, req apitypes.DeployRequest, files site) *apitypes.DeployResult {
	e.t.Helper()
	res, err := e.deploy(token, req, files)
	e.must(err)
	return res
}

// get fetches a path from a site host (e.g. docs.pages.localhost) through the public listener.
func (e *env) get(host, path string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, e.url+path, nil)
	req.Host = host
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// body fetches a page and returns status and body.
func (e *env) body(host, path string) (int, string) {
	e.t.Helper()
	resp := e.get(host, path)
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// siteURL is the URL the server reports for a site host.
func (e *env) siteURL(host string) string { return "http://" + host + ":" + e.port }

// enable enables a namespace with the given session.
func (e *env) enable(session, ns string) {
	e.t.Helper()
	e.must(e.call("POST", "/api/v1/namespaces", session, map[string]string{"namespace": ns}, nil))
}
