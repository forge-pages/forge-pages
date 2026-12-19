package throttle

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestPerPolicyLimitAndCooldown(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for i := range 4 {
		if ok, _ := l.Allow("1.2.3.4", "p"); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
		if d := l.Fail("1.2.3.4", "p"); d != 0 {
			t.Fatalf("attempt %d locked for %v", i+1, d)
		}
	}
	if d := l.Fail("1.2.3.4", "p"); d != time.Minute {
		t.Fatalf("fifth failure: cooldown %v, want 1m", d)
	}
	if ok, wait := l.Allow("1.2.3.4", "p"); ok || wait != time.Minute {
		t.Fatalf("Allow during cooldown = %v, %v", ok, wait)
	}
	// Other policies and other IPs are unaffected: no global lock.
	if ok, _ := l.Allow("1.2.3.4", "q"); !ok {
		t.Fatal("other policy locked")
	}
	if ok, _ := l.Allow("5.6.7.8", "p"); !ok {
		t.Fatal("policy locked for another IP")
	}
	c.Advance(time.Minute)
	if ok, _ := l.Allow("1.2.3.4", "p"); !ok {
		t.Fatal("still locked after cooldown")
	}
	// The next lockout within an hour lasts twice as long, then four times.
	for range 4 {
		l.Fail("1.2.3.4", "p")
	}
	if d := l.Fail("1.2.3.4", "p"); d != 2*time.Minute {
		t.Fatalf("second lockout %v, want 2m", d)
	}
	c.Advance(2 * time.Minute)
	for range 4 {
		l.Fail("1.2.3.4", "p")
	}
	if d := l.Fail("1.2.3.4", "p"); d != 4*time.Minute {
		t.Fatalf("third lockout %v, want 4m", d)
	}
	// Recovery: after an hour without lockouts the cooldown starts over.
	c.Advance(2 * time.Hour)
	for range 4 {
		l.Fail("1.2.3.4", "p")
	}
	if d := l.Fail("1.2.3.4", "p"); d != time.Minute {
		t.Fatalf("lockout after recovery %v, want 1m", d)
	}
}

func TestWindowResets(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for range 4 {
		l.Fail("ip", "p")
	}
	c.Advance(time.Minute)
	for range 4 {
		if d := l.Fail("ip", "p"); d != 0 {
			t.Fatal("failures of an earlier window counted")
		}
	}
}

func TestSuccessResetsPolicyCounter(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for range 4 {
		l.Fail("ip", "p")
	}
	l.Succeed("ip", "p")
	for range 4 {
		if d := l.Fail("ip", "p"); d != 0 {
			t.Fatal("counter survived a success")
		}
	}
}

func TestCrossProjectIPLimit(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	var d time.Duration
	for i := range 30 {
		d = l.Fail("ip", string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if d != time.Minute {
		t.Fatalf("30th failure across policies: cooldown %v, want 1m", d)
	}
	if ok, _ := l.Allow("ip", "fresh"); ok {
		t.Fatal("IP limit not applied to a fresh policy")
	}
	if ok, _ := l.Allow("other", "fresh"); !ok {
		t.Fatal("another IP locked")
	}
}

func TestBounded(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	l.MaxIPs = 100
	for i := range 1000 {
		l.Fail(string(rune(i+1000)), "p")
	}
	if n := l.Len(); n > 100 {
		t.Fatalf("%d IPs tracked, max 100", n)
	}
}

func TestClientIP(t *testing.T) {
	for addr, want := range map[string]string{
		"192.0.2.1:5555":                 "192.0.2.1",
		"[2001:db8:1:2:3:4:5:6]:443":     "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff:4:5:6]:9999": "2001:db8:1:2::/64",
		"[::ffff:192.0.2.9]:1":           "192.0.2.9",
	} {
		r := &http.Request{RemoteAddr: addr, Header: http.Header{"X-Forwarded-For": {"203.0.113.7"}}}
		if got := ClientIP(r); got != want {
			t.Errorf("ClientIP(%s) = %s, want %s", addr, got, want)
		}
	}
}
