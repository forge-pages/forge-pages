package tlsprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
	"github.com/mholt/acmez/v3/acme"
	"go.uber.org/zap"
)

func sharedLock(context.Context, bool) (func(), error) { return func() {}, nil }

func TestIssuerConfiguration(t *testing.T) {
	t.Parallel()
	for staging, want := range map[bool]string{
		false: "https://acme-v02.api.letsencrypt.org/directory", true: "https://acme-staging-v02.api.letsencrypt.org/directory",
	} {
		p, err := New(Options{
			BaseDomain: "pages.example.test", Zone: "example.test", Email: "a@example.test", APIKey: "k", SecretAPIKey: "s",
			Staging: staging, Dir: t.TempDir(), Lock: sharedLock, HTTPListen: "127.0.0.1:8080",
		})
		if err != nil {
			t.Fatal(err)
		}
		c := p.Certificates
		for name, dns01 := range map[string]bool{
			"pages.example.test": false, "www.customer.test": false, "*.pages.example.test": true, "*.docs.pages.example.test": true,
		} {
			cfg := c.config(name)
			if len(cfg.Issuers) != 1 || cfg.OnDemand != nil || cfg.DisableARI || !cfg.OCSP.DisableStapling {
				t.Errorf("%s: unexpected configuration", name)
			}
			iss, ok := cfg.Issuers[0].(*certmagic.ACMEIssuer)
			if !ok {
				t.Fatalf("%s: issuer %T; CertMagic doesn't announce renewals of another type", name, cfg.Issuers[0])
			}
			if iss.CA != want || iss.TestCA != "" {
				t.Errorf("%s: CA %q, test CA %q", name, iss.CA, iss.TestCA)
			}
			if (iss.DNS01Solver != nil) != dns01 || iss.DisableHTTPChallenge != dns01 || !iss.DisableTLSALPNChallenge {
				t.Errorf("%s: wrong challenge type", name)
			}
		}
		if err := p.Close(t.Context()); err != nil {
			t.Error(err)
		}
		if err := p.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}
}

// CertMagic asks before each order, also for renewals it starts on its own.
func TestOrdersAreGated(t *testing.T) {
	t.Parallel()
	p, err := New(Options{
		BaseDomain: "example.test", Zone: "example.test", Email: "a@example.test", APIKey: "k", SecretAPIKey: "s",
		Dir: t.TempDir(), Lock: sharedLock, HTTPListen: "127.0.0.1:8080",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close(t.Context()) }()
	c := p.Certificates
	ask := func() error {
		return c.event(t.Context(), "cert_obtaining", map[string]any{"identifier": "www.customer.test", "renewal": true})
	}
	if err := ask(); !errors.Is(err, ErrReleased) {
		t.Errorf("a name not in use: %v", err)
	}
	if _, err := c.Load(t.Context(), "www.customer.test"); err != nil {
		t.Fatal(err)
	}
	if err := ask(); err != nil {
		t.Error(err)
	}
	at := time.Now().Add(time.Hour)
	_ = c.event(t.Context(), "cert_failed", map[string]any{
		"identifier": "www.customer.test", "renewal": true,
		"error": error(acme.Problem{Status: 429, Detail: "retry after " + at.UTC().Format(time.DateTime) + " UTC"}),
	})
	if got, ok := RetryAt(ask()); !ok || !got.Equal(at.Truncate(time.Second)) {
		t.Errorf("a rate limit that still applies: retry at %v", got)
	}
	c.Release("www.customer.test")
	if err := ask(); !errors.Is(err, ErrReleased) {
		t.Errorf("a released name: %v", err)
	}
}

func TestChallengeRecordScope(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer s.Close()
	const zone = "example.test"
	c := challengeRecords{&DNS{api: newPorkbun(s.URL, zone, "k", "s", slog.New(slog.DiscardHandler)), base: "pages.example.test"}}
	good := libdns.TXT{Name: "_acme-challenge.docs.pages", Text: "x"}
	for name, tc := range map[string]struct {
		zone    string
		records []libdns.Record
	}{
		"lookalike prefix":       {"notexample.test.", []libdns.Record{good}},
		"lookalike suffix":       {"example.test.evil.test.", []libdns.Record{good}},
		"child zone":             {"pages.example.test.", []libdns.Record{good}},
		"parent zone":            {"test.", []libdns.Record{good}},
		"no zone":                {"", []libdns.Record{good}},
		"zone apex":              {zone, []libdns.Record{libdns.TXT{Name: "@"}}},
		"challenge of the zone":  {zone, []libdns.Record{libdns.TXT{Name: "_acme-challenge"}}},
		"base":                   {zone, []libdns.Record{libdns.TXT{Name: "pages"}}},
		"project":                {zone, []libdns.Record{libdns.TXT{Name: "docs.pages"}}},
		"lookalike base":         {zone, []libdns.Record{libdns.TXT{Name: "_acme-challenge.docs.notpages"}}},
		"lookalike prefix label": {zone, []libdns.Record{libdns.TXT{Name: "x_acme-challenge.docs.pages"}}},
		"below a project":        {zone, []libdns.Record{libdns.TXT{Name: "_acme-challenge.a.docs.pages"}}},
		"wildcard":               {zone, []libdns.Record{libdns.TXT{Name: "_acme-challenge.*.pages"}}},
		"other type":             {zone, []libdns.Record{libdns.CNAME{Name: "_acme-challenge.docs.pages", Target: "x"}}},
		"one of two":             {zone, []libdns.Record{good, libdns.TXT{Name: "www"}}},
	} {
		if _, err := c.AppendRecords(t.Context(), tc.zone, tc.records); err == nil {
			t.Errorf("%s: added", name)
		}
		if _, err := c.DeleteRecords(t.Context(), tc.zone, tc.records); err == nil {
			t.Errorf("%s: deleted", name)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("%d requests", requests.Load())
	}
	for _, name := range []string{"_acme-challenge.docs.pages", "_ACME-challenge.pages"} {
		if _, err := c.check("Example.test.", []libdns.Record{libdns.TXT{Name: name}}); err != nil {
			t.Error(err)
		}
	}
}

func TestPorkbunRedactsWarnings(t *testing.T) {
	t.Parallel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"SUCCESS","records":[],"warnings":["check the-key-secret and the-key"]}`)
	}))
	defer s.Close()

	var logs strings.Builder
	p := newPorkbun(s.URL, "example.test", "the-key", "the-key-secret", slog.New(slog.NewTextHandler(&logs, nil)))
	if _, err := p.records(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := logs.String(); !strings.Contains(got, "check [redacted] and [redacted]") || strings.Contains(got, "the-key") {
		t.Errorf("unexpected warning: %s", got)
	}
}

func TestPorkbunResponses(t *testing.T) {
	t.Parallel()
	var elsewhere atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    string // in the error; empty for success
		retry   bool
	}{
		"string and number ids, unknown type": {func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"status":"SUCCESS","records":[{"id":"7","name":"A.Example.test","type":"https","content":"1 ."},{"id":8,"name":"b.example.test","type":"A","content":"192.0.2.1","prio":null}]}`)
		}, "", false},
		"no records": {func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"status":"SUCCESS"}`) }, "no records", false},
		"no status":  {func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"records":[]}`) }, "HTTP 200", false},
		"not JSON":   {func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<html>`) }, "invalid response", false},
		"gateway error": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `<html>`)
		}, "HTTP 502", false},
		"success body with an error status": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"status":"SUCCESS","records":[]}`)
		}, "HTTP 500", false},
		"huge": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat(" ", maxPorkbunResponse+1)))
		}, "too large", false},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		}, "HTTP 307", false},
		"retry date": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusServiceUnavailable)
		}, "HTTP 503", true},
		"echoed credentials": {func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ERROR", "message": "bad " + body["apikey"] + " " + body["secretapikey"] + "\x1b[31m\nline"})
		}, "bad [redacted] [redacted] [31m line", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := httptest.NewServer(tc.handler)
			defer s.Close()
			records, err := newPorkbun(s.URL, "example.test", "the-key", "the-secret", slog.New(slog.DiscardHandler)).records(t.Context())
			if tc.want == "" {
				want := []Record{{"7", "a.example.test", "HTTPS", "1 ."}, {"8", "b.example.test", "A", "192.0.2.1"}}
				if err != nil || !slices.Equal(records, want) {
					t.Errorf("%v, %v", records, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v", err)
			}
			if _, ok := RetryAt(err); ok != tc.retry {
				t.Errorf("retry time: %t", ok)
			}
		})
	}
	if elsewhere.Load() != 0 {
		t.Error("the credentials were sent to another server")
	}
}

func TestPorkbunRefusesTheApex(t *testing.T) {
	t.Parallel()
	p := newPorkbun("http://127.0.0.1:1", "example.test", "k", "s", slog.New(slog.DiscardHandler))
	for _, name := range []string{"example.test", "notexample.test", "example.test.evil.test", ".example.test", ""} {
		if err := p.create(t.Context(), name, "CNAME", "x"); err == nil || !strings.Contains(err.Error(), "not below") {
			t.Errorf("%q: %v", name, err)
		}
		if err := p.removeTXT(t.Context(), name); err == nil || !strings.Contains(err.Error(), "not below") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestStorageLocks(t *testing.T) {
	t.Parallel()
	s := newStorage(t.TempDir(), sharedLock, 2)
	lock := func(name string) error {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		return s.Lock(ctx, orderLock+name)
	}
	unlock := func(name string) {
		t.Helper()
		if err := s.Unlock(t.Context(), orderLock+name); err != nil {
			t.Error(err)
		}
	}
	if err := lock("*.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := lock("example.test"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a name and its wildcard at the same time: %v", err)
	}
	if err := lock("*.docs.example.test"); err != nil {
		t.Fatal(err)
	}
	if err := lock("www.customer.test"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("more orders than allowed: %v", err)
	}
	// Other locks of CertMagic, such as for registering the account during an order, need no slot.
	if err := s.Lock(t.Context(), "account"); err != nil {
		t.Error(err)
	}
	if err := s.Unlock(t.Context(), "account"); err != nil {
		t.Error(err)
	}
	unlock("*.example.test")
	if err := lock("www.customer.test"); err != nil { // neither its file lock nor a slot leaked
		t.Error(err)
	}
	unlock("www.customer.test")
	unlock("*.docs.example.test")
	if s.ordering() {
		t.Error("a slot leaked")
	}
}

func TestStorageWritesUnderTheLock(t *testing.T) {
	t.Parallel()
	held, locked := 0, 0
	var busy error
	s := newStorage(t.TempDir(), func(ctx context.Context, exclusive bool) (func(), error) {
		if ctx.Err() != nil || exclusive || held != 0 {
			t.Errorf("context %v, exclusive %t, held %d", ctx.Err(), exclusive, held)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("no time limit")
		}
		if busy != nil {
			return nil, busy
		}
		held++
		locked++
		return func() { held-- }, nil
	}, 1)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Store(cancelled, "certificates/ca/a.test/a.test.key", []byte("x")); err != nil {
		t.Error(err)
	}
	if err := s.Delete(cancelled, "certificates/ca/a.test"); err != nil {
		t.Error(err)
	}
	if _, err := s.Load(t.Context(), "certificates/ca/a.test/a.test.key"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if locked != 2 || held != 0 {
		t.Errorf("locked %d times, %d still held", locked, held)
	}
	busy = errors.New("backup")
	if err := s.Store(t.Context(), "a", nil); !errors.Is(err, busy) || s.Exists(t.Context(), "a") {
		t.Errorf("written without the lock: %v", err)
	}
}

func TestSafeErrors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	token := "evaGxfADs6pSRb2LAv9IZf17Dt3juxGJ-PCt92wr-oA"
	limited := acme.Problem{Type: acme.ProblemTypeRateLimited, Status: 429, Detail: "too many, retry after 2026-12-18 03:04:05 UTC: see x"}
	host := strings.Repeat("a", 50) + ".example.test"
	for name, tc := range map[string]struct {
		err   error
		want  string
		retry time.Time
	}{
		"rate limit with a time": {
			fmt.Errorf("obtain: %w", limited), "certificate authority: too many, retry after 2026-12-18 03:04:05 UTC: see x (rateLimited)",
			time.Date(2026, 12, 18, 3, 4, 5, 0, time.UTC),
		},
		"rate limit without": {acme.Problem{Status: 429, Detail: "slow down"}, "certificate authority: slow down", now.Add(time.Hour)},
		"subproblems": {
			acme.Problem{Type: acme.ProblemTypeDNS, Detail: "failed", Subproblems: []acme.Subproblem{{
				Problem: acme.Problem{Detail: "NXDOMAIN"}, Identifier: acme.Identifier{Value: "a.test"},
			}}}, "certificate authority: failed; a.test: NXDOMAIN (dns)", time.Time{},
		},
		"tokens":          {errors.New("challenge " + token + "." + token + " failed at " + host), "challenge [redacted].[redacted] failed at " + host, time.Time{}},
		"control":         {errors.New("a\x00b\x1b[0m\r\n\tc\u202e"), "a b [0m c", time.Time{}},
		"own error":       {fmt.Errorf("[x] %w", &Error{msg: "clear", retryAt: now}), "clear", now},
		"own conflict":    {fmt.Errorf("[x] %w", &ConflictError{Label: "docs", Records: []Record{{Type: "A", Name: "docs.example.test"}}}), `DNS records conflict with the project name "docs": A at docs.example.test. Remove them from the DNS zone or use another project name.`, time.Time{}},
		"length is bound": {errors.New(strings.Repeat("x ", 1000)), strings.Repeat("x ", 250) + "…", time.Time{}},
	} {
		got := safe(tc.err, now)
		at, _ := RetryAt(got)
		if got.Error() != tc.want || !at.Equal(tc.retry) {
			t.Errorf("%s: %q, retry at %v", name, got, at)
		}
	}
	if safe(nil, now) != nil {
		t.Error("nil isn't kept")
	}
	if err := safe(fmt.Errorf("x: %w", context.Canceled), now); !errors.Is(err, context.Canceled) {
		t.Error("the cause is lost")
	}
}

func TestLogKeepsKnownFieldsOnly(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	l := zap.New(&logCore{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}).With(zap.String("identifier", "a.test"))
	l.Info("account", zap.String("key", "secret-a"))
	l.Error("will retry", zap.String("key_auth", "secret-b"), zap.Error(errors.New("token evaGxfADs6pSRb2LAv9IZf17Dt3juxGJ-PCt92wr-oA")))
	got := out.String()
	if strings.Contains(got, "secret") || strings.Contains(got, "evaGx") || strings.Count(got, "\n") != 1 ||
		!strings.Contains(got, `identifier=a.test error="token [redacted]"`) {
		t.Error(got)
	}
}

func TestKeyedMutex(t *testing.T) {
	t.Parallel()
	var k keyedMutex
	unlock, err := k.lock(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := k.lock(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	other, err := k.lock(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	if unlock, err = k.lock(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	unlock()
	if len(k.locks) != 0 {
		t.Errorf("%d locks kept", len(k.locks))
	}
}
