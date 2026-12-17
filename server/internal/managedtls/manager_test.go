package managedtls

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/tlsprovider"
)

type testIssuer struct {
	Certificates
	mu      sync.Mutex
	state   tlsprovider.Status
	orders  int
	started chan struct{}
	proceed chan struct{}
}

func (i *testIssuer) Load(_ context.Context, name string) (tlsprovider.Status, error) {
	return i.Status(name), nil
}
func (i *testIssuer) Stored(context.Context) ([]string, error) { return nil, nil }
func (i *testIssuer) Status(string) tlsprovider.Status {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.state
}

func (i *testIssuer) Issue(ctx context.Context, name string) error {
	i.mu.Lock()
	i.orders++
	if i.orders == 1 {
		close(i.started)
	}
	i.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-i.proceed:
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.state = tlsprovider.Status{Name: name, Managed: true, Usable: true, NotAfter: time.Now().Add(time.Hour)}
	return nil
}

type offlineDNS struct{ DNS }

func (offlineDNS) Zone(context.Context) (Zone, error) { return nil, context.DeadlineExceeded }

func TestWaiterCancellationDoesNotCancelSharedOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const name = "*.pages.test"
	issuer := &testIssuer{started: make(chan struct{}), proceed: make(chan struct{})}
	m := New(Options{Store: st, BaseDomain: "pages.test", Names: []string{name}, DNS: offlineDNS{}, Certificates: issuer, Now: time.Now, Log: slog.Default()})
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-issuer.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	wait, stop := context.WithCancel(ctx)
	defer stop()
	if err := m.WaitProject(wait, "docs", false, func(string, string) { stop() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	for range 10 {
		m.Changed()
		if _, err := m.Retry(name); err != nil {
			t.Fatal(err)
		}
	}
	close(issuer.proceed)
	if err := m.WaitProject(ctx, "another", false, nil); err != nil {
		t.Fatal(err)
	}
	if s, err := m.Retry(name); err != nil || s.State != apitypes.TLSReady {
		t.Fatalf("healthy retry: %+v %v", s, err)
	}
	issuer.mu.Lock()
	defer issuer.mu.Unlock()
	if issuer.orders != 1 {
		t.Fatalf("issued %d times", issuer.orders)
	}
}

func TestRetryDeadlineAndRenewal(t *testing.T) {
	now := time.Now()
	limit := now.Add(time.Hour)
	m := New(Options{Now: func() time.Time { return now }})
	e := &entry{routed: true, next: now.Add(time.Minute)}
	if at, ok := m.nextAttempt(e, tlsprovider.Status{RetryAt: limit}); !ok || !at.Equal(limit) {
		t.Fatalf("CA limit: %v %v", at, ok)
	}
	if _, ok := m.nextAttempt(e, tlsprovider.Status{Managed: true}); ok {
		t.Fatal("expired managed certificate acquired a second retry owner")
	}
}
