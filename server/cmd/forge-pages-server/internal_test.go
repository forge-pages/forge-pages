package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// privateListener is a running server's private listener with the given certificates.
func privateListener(t *testing.T, certs ...apitypes.TLSStatus) string {
	t.Helper()
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	m.HandleFunc("GET /tls/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(apitypes.TLSInventory{Certificates: append([]apitypes.TLSStatus{}, certs...)})
	})
	ts := httptest.NewServer(m)
	t.Cleanup(ts.Close)
	return strings.TrimPrefix(ts.URL, "http://")
}

func TestTLSStatus(t *testing.T) {
	expires := time.Date(2027, 3, 1, 12, 30, 0, 0, time.UTC)
	t.Setenv("FORGE_PAGES_INTERNAL_LISTEN", privateListener(t,
		apitypes.TLSStatus{Hostname: "pages.example.com", State: apitypes.TLSReady, ExpiresAt: &expires, RenewalError: "Porkbun is unavailable"},
		apitypes.TLSStatus{Hostname: "*.docs.pages.example.com", State: apitypes.TLSFailed, LastError: "docs has an MX record", NextAttempt: &expires},
		apitypes.TLSStatus{Hostname: "*.blog.pages.example.com", State: apitypes.TLSNotRequested},
	))
	out, err := run(t, "tls", "status")
	if err != nil {
		t.Fatal(err)
	}
	want := `HOSTNAME                  STATE          EXPIRES               NEXT ATTEMPT
pages.example.com         ready          2027-03-01 12:30 UTC  -
*.docs.pages.example.com  failed         -                     2027-03-01 12:30 UTC
*.blog.pages.example.com  not requested  -                     -

pages.example.com: renewal failed: Porkbun is unavailable

*.docs.pages.example.com: docs has an MX record
`
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}

	out, err = run(t, "tls", "status", "--json")
	var inv apitypes.TLSInventory
	if err != nil || json.Unmarshal([]byte(out), &inv) != nil || len(inv.Certificates) != 3 || inv.Certificates[1].LastError == "" {
		t.Errorf("--json: %q, %v", out, err)
	}
}

func TestTLSStatusInLocalHTTPMode(t *testing.T) {
	t.Setenv("FORGE_PAGES_INTERNAL_LISTEN", privateListener(t))
	if out, err := run(t, "tls", "status"); err != nil || !strings.Contains(out, "manages no certificates") {
		t.Errorf("text: %q, %v", out, err)
	}
	if out, err := run(t, "tls", "status", "--json"); err != nil || strings.Join(strings.Fields(out), "") != `{"certificates":[]}` {
		t.Errorf("json: %q, %v", out, err)
	}
}

func TestCommandsNeedARunningServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FORGE_PAGES_INTERNAL_LISTEN", l.Addr().String())
	_ = l.Close()
	for _, args := range [][]string{{"tls", "status"}, {"healthcheck"}} {
		if out, err := run(t, args...); err == nil || out != "" {
			t.Errorf("%v: %q, %v", args, out, err)
		}
	}
}

func TestHealthcheckUsesThePrivateListener(t *testing.T) {
	addr := privateListener(t)
	_, port, _ := net.SplitHostPort(addr)
	cfg := filepath.Join(t.TempDir(), "server.yml")
	for _, listen := range []string{addr, ":" + port, "0.0.0.0:" + port} {
		yml := fmt.Sprintf("public_url: http://pages.localhost\nbase_domain: pages.localhost\ninternal_listen: %q\n", listen)
		if err := os.WriteFile(cfg, []byte(yml), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := run(t, "--config", cfg, "healthcheck"); err != nil {
			t.Errorf("internal_listen %q: %v", listen, err)
		}
	}
	if _, err := run(t, "healthcheck", "--url", "http://"+addr+"/missing"); err == nil {
		t.Error("a 404 passed")
	}
}

func TestInternalURL(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yml")
	for listen, want := range map[string]string{
		"": "http://127.0.0.1:8081/x", ":9": "http://127.0.0.1:9/x", "[::]:9": "http://[::1]:9/x", "10.0.0.5:9": "http://10.0.0.5:9/x",
	} {
		t.Setenv("FORGE_PAGES_INTERNAL_LISTEN", listen)
		if got, err := internalURL(missing, "/x"); err != nil || got != want {
			t.Errorf("internal_listen %q: %q, %v; want %q", listen, got, err, want)
		}
	}
}
