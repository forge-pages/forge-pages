package throttle

import (
	"net/http"
	"net/netip"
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

// allow reports whether an attempt may start now, without starting one.
func (l *Limiter) allow(ip, policy string) (bool, time.Duration) {
	finish, wait, ok := l.Begin(ip, policy)
	if ok {
		finish(Aborted)
	}
	return ok, wait
}

// failOnce runs one failed attempt; it reports the cooldown that started, or -1 if it was refused.
func (l *Limiter) failOnce(ip, policy string) time.Duration {
	finish, _, ok := l.Begin(ip, policy)
	if !ok {
		return -1
	}
	return finish(Failed)
}

func TestPerPolicyLimitAndCooldown(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for i := range 4 {
		if ok, _ := l.allow("1.2.3.4", "p"); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
		if d := l.failOnce("1.2.3.4", "p"); d != 0 {
			t.Fatalf("attempt %d locked for %v", i+1, d)
		}
	}
	if d := l.failOnce("1.2.3.4", "p"); d != time.Minute {
		t.Fatalf("fifth failure: cooldown %v, want 1m", d)
	}
	if ok, wait := l.allow("1.2.3.4", "p"); ok || wait != time.Minute {
		t.Fatalf("Allow during cooldown = %v, %v", ok, wait)
	}
	// Other policies and other IPs are unaffected: no global lock.
	if ok, _ := l.allow("1.2.3.4", "q"); !ok {
		t.Fatal("other policy locked")
	}
	if ok, _ := l.allow("5.6.7.8", "p"); !ok {
		t.Fatal("policy locked for another IP")
	}
	c.Advance(time.Minute)
	if ok, _ := l.allow("1.2.3.4", "p"); !ok {
		t.Fatal("still locked after cooldown")
	}
	// The next lockout within an hour lasts twice as long, then four times.
	for range 4 {
		l.failOnce("1.2.3.4", "p")
	}
	if d := l.failOnce("1.2.3.4", "p"); d != 2*time.Minute {
		t.Fatalf("second lockout %v, want 2m", d)
	}
	c.Advance(2 * time.Minute)
	for range 4 {
		l.failOnce("1.2.3.4", "p")
	}
	if d := l.failOnce("1.2.3.4", "p"); d != 4*time.Minute {
		t.Fatalf("third lockout %v, want 4m", d)
	}
	// Recovery: after an hour without lockouts the cooldown starts over.
	c.Advance(2 * time.Hour)
	for range 4 {
		l.failOnce("1.2.3.4", "p")
	}
	if d := l.failOnce("1.2.3.4", "p"); d != time.Minute {
		t.Fatalf("lockout after recovery %v, want 1m", d)
	}
}

func TestWindowResets(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for range 4 {
		l.failOnce("ip", "p")
	}
	c.Advance(time.Minute)
	for range 4 {
		if d := l.failOnce("ip", "p"); d != 0 {
			t.Fatal("failures of an earlier window counted")
		}
	}
}

func TestSuccessResetsPolicyCounter(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	for range 4 {
		l.failOnce("ip", "p")
	}
	finish, _, _ := l.Begin("ip", "p")
	finish(Succeeded)
	for range 4 {
		if d := l.failOnce("ip", "p"); d != 0 {
			t.Fatal("counter survived a success")
		}
	}
}

func TestCrossProjectIPLimit(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	var d time.Duration
	for i := range 30 {
		d = l.failOnce("ip", string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if d != time.Minute {
		t.Fatalf("30th failure across policies: cooldown %v, want 1m", d)
	}
	if ok, _ := l.allow("ip", "fresh"); ok {
		t.Fatal("IP limit not applied to a fresh policy")
	}
	if ok, _ := l.allow("other", "fresh"); !ok {
		t.Fatal("another IP locked")
	}
}

func TestBounded(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	l.MaxIPs = 100
	for i := range 1000 {
		l.failOnce(string(rune(i+1000)), "p")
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
		if got := ClientIP(r, nil); got != want {
			t.Errorf("ClientIP(%s) = %s, want %s", addr, got, want)
		}
	}
}

func TestClientIPBehindTrustedProxy(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	for _, tc := range []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"untrusted peer ignores the header", "192.0.2.1:1", []string{"203.0.113.7"}, "192.0.2.1"},
		{"trusted peer", "10.0.0.2:1", []string{"203.0.113.7"}, "203.0.113.7"},
		{"right-most untrusted hop", "10.0.0.2:1", []string{"198.51.100.1, 203.0.113.7, 10.0.0.3"}, "203.0.113.7"},
		{"several headers", "[::1]:1", []string{"198.51.100.1", "203.0.113.7"}, "203.0.113.7"},
		{"no header", "10.0.0.2:1", nil, "10.0.0.2"},
		{"malformed hop stops the walk", "10.0.0.2:1", []string{"203.0.113.7, junk"}, "10.0.0.2"},
		{"IPv6 client grouped", "10.0.0.2:1", []string{"2001:db8:1:2:3:4:5:6"}, "2001:db8:1:2::/64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &http.Request{RemoteAddr: tc.remote, Header: http.Header{"X-Forwarded-For": tc.xff}}
			if got := ClientIP(r, trusted); got != tc.want {
				t.Errorf("ClientIP = %s, want %s", got, tc.want)
			}
		})
	}
}

// Concurrent attempts are counted while they run: a burst can't start more attempts than the
// limits allow failures, and one IP runs at most MaxInFlightPerIP at once.
func TestRunningAttemptsCount(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(5, 30, c.Now)
	var finishes []func(Outcome) time.Duration
	for range MaxInFlightPerIP {
		finish, _, ok := l.Begin("ip", "p")
		if !ok {
			t.Fatal("attempt within the in-flight limit refused")
		}
		finishes = append(finishes, finish)
	}
	if ok, wait := l.allow("ip", "q"); ok || wait != time.Second {
		t.Fatalf("attempt beyond the in-flight limit = %v, %v; want refused for 1s", ok, wait)
	}
	if ok, _ := l.allow("other", "p"); !ok {
		t.Fatal("another IP refused")
	}
	for _, f := range finishes {
		f(Failed)
	}
	// Three failures recorded: two more may run at once, not three.
	f1, _, ok1 := l.Begin("ip", "p")
	f2, _, ok2 := l.Begin("ip", "p")
	if !ok1 || !ok2 {
		t.Fatal("attempts below the limit refused")
	}
	if ok, wait := l.allow("ip", "p"); ok || wait != time.Second {
		t.Fatalf("attempt that could exceed the limit = %v, %v; want refused for 1s", ok, wait)
	}
	f1(Aborted)
	if d := f2(Failed); d != 0 {
		t.Fatalf("fourth failure locked for %v", d)
	}
	if f2(Failed) != 0 {
		t.Fatal("finish counted twice")
	}
	if d := l.failOnce("ip", "p"); d != time.Minute {
		t.Fatalf("fifth failure: cooldown %v, want 1m", d)
	}
}

func TestHit(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	l := New(3, 3, c.Now)
	for i := range 3 {
		if _, ok := l.Hit("ip", "start"); !ok {
			t.Fatalf("hit %d refused", i+1)
		}
	}
	if wait, ok := l.Hit("ip", "start"); ok || wait != time.Minute {
		t.Fatalf("fourth hit = %v, %v; want refused for 1m", wait, ok)
	}
	if _, ok := l.Hit("other", "start"); !ok {
		t.Fatal("another IP refused")
	}
	c.Advance(time.Minute)
	if _, ok := l.Hit("ip", "start"); !ok {
		t.Fatal("still refused after the cooldown")
	}
}
