// Package throttle limits failed password attempts per client IP and policy, and per client IP
// across all policies (spec 11.6). It never locks a policy for everyone. Counters live in memory and
// are bounded.
package throttle

import (
	"net"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Window is the period the limits count failures in.
const Window = time.Minute

// MaxCooldown caps the cooldown that grows with repeated lockouts.
const MaxCooldown = time.Hour

// strikeMemory is how long a lockout counts towards a longer next cooldown.
const strikeMemory = time.Hour

// Defaults for the bounds of the counters.
const (
	defaultMaxIPs      = 100_000
	maxPoliciesPerIP   = 64
	evictionFractionOf = 10 // evict a tenth of the entries when full
)

// Limiter counts failures.
type Limiter struct {
	PerIPAndPolicy int // failures per Window per IP and policy
	PerIP          int // failures per Window per IP across policies
	Now            func() time.Time
	MaxIPs         int // 0: 100 000

	mu  sync.Mutex
	ips map[string]*ipState
}

type counter struct {
	start time.Time // of the current window
	n     int
}

func (c *counter) add(now time.Time) int {
	if now.Sub(c.start) >= Window {
		c.start, c.n = now, 0
	}
	c.n++
	return c.n
}

type policyState struct {
	counter
	until    time.Time // locked until
	strikes  int
	lastSeen time.Time
}

type ipState struct {
	all      policyState
	policies map[string]*policyState
	lastSeen time.Time
}

// New returns a limiter with the given limits.
func New(perIPAndPolicy, perIP int, now func() time.Time) *Limiter {
	return &Limiter{PerIPAndPolicy: perIPAndPolicy, PerIP: perIP, Now: now}
}

// Allow reports whether an attempt from ip on policy may be made now; otherwise it returns how long
// to wait.
func (l *Limiter) Allow(ip, policy string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	st := l.ips[ip]
	if st == nil {
		return true, 0
	}
	wait := st.all.until.Sub(now)
	if p := st.policies[policy]; p != nil {
		wait = max(wait, p.until.Sub(now))
	}
	if wait > 0 {
		return false, roundUp(wait)
	}
	return true, 0
}

// Fail records a failed attempt. It returns the cooldown that starts now, if a limit was reached.
func (l *Limiter) Fail(ip, policy string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	st := l.state(ip, now)
	p := st.policies[policy]
	if p == nil {
		if len(st.policies) >= maxPoliciesPerIP {
			evictOldestPolicy(st.policies)
		}
		p = &policyState{}
		st.policies[policy] = p
	}
	p.lastSeen = now
	var wait time.Duration
	if p.add(now) >= l.PerIPAndPolicy {
		wait = max(wait, lock(p, now))
	}
	if st.all.add(now) >= l.PerIP {
		wait = max(wait, lock(&st.all, now))
	}
	return roundUp(wait)
}

// Succeed records a successful attempt: the policy's counter for this IP starts over.
func (l *Limiter) Succeed(ip, policy string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.ips[ip]; st != nil {
		delete(st.policies, policy)
	}
}

// lock starts a cooldown that doubles with every lockout within strikeMemory.
func lock(p *policyState, now time.Time) time.Duration {
	if now.Sub(p.until) > strikeMemory {
		p.strikes = 0
	}
	p.strikes++
	d := Window
	for i := 1; i < p.strikes && d < MaxCooldown; i++ {
		d *= 2
	}
	d = min(d, MaxCooldown)
	p.until = now.Add(d)
	p.counter = counter{}
	return d
}

func (l *Limiter) state(ip string, now time.Time) *ipState {
	if l.ips == nil {
		l.ips = map[string]*ipState{}
	}
	st := l.ips[ip]
	if st == nil {
		maxIPs := l.MaxIPs
		if maxIPs <= 0 {
			maxIPs = defaultMaxIPs
		}
		if len(l.ips) >= maxIPs {
			l.evict(now, maxIPs)
		}
		st = &ipState{policies: map[string]*policyState{}}
		l.ips[ip] = st
	}
	st.lastSeen = now
	return st
}

// evict drops idle entries, and if that isn't enough the least recently seen tenth.
func (l *Limiter) evict(now time.Time, maxIPs int) {
	for ip, st := range l.ips {
		if idle(st, now) {
			delete(l.ips, ip)
		}
	}
	if len(l.ips) < maxIPs {
		return
	}
	type seen struct {
		ip string
		at time.Time
	}
	all := make([]seen, 0, len(l.ips))
	for ip, st := range l.ips {
		all = append(all, seen{ip, st.lastSeen})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	for _, s := range all[:max(1, len(all)/evictionFractionOf)] {
		delete(l.ips, s.ip)
	}
}

// idle reports whether an entry no longer affects any decision.
func idle(st *ipState, now time.Time) bool {
	if now.Sub(st.lastSeen) < Window || now.Sub(st.all.until) < strikeMemory {
		return false
	}
	for _, p := range st.policies {
		if now.Sub(p.until) < strikeMemory {
			return false
		}
	}
	return true
}

func evictOldestPolicy(m map[string]*policyState) {
	var oldest string
	var at time.Time
	for k, p := range m {
		if oldest == "" || p.lastSeen.Before(at) {
			oldest, at = k, p.lastSeen
		}
	}
	delete(m, oldest)
}

// Len returns the number of tracked IPs (tests).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.ips)
}

func roundUp(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return (d + time.Second - 1).Truncate(time.Second)
}

// ClientIP returns the address the limits count: the TCP peer, never a forwarded header, with IPv6
// addresses grouped by /64 because a single client usually controls a whole /64.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}
