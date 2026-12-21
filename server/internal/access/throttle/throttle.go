// Package throttle limits password attempts per client IP and policy, and per client IP across all
// policies (spec 11.6). It never locks a policy for everyone. Attempts are counted while they run,
// so concurrent requests can't all start before the first failure is recorded. Counters live in
// memory and are bounded.
package throttle

import (
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// Window is the period the limits count failures in.
const Window = time.Minute

// MaxCooldown caps the cooldown that grows with repeated lockouts.
const MaxCooldown = time.Hour

// MaxInFlightPerIP bounds the attempts one IP may have running at once.
const MaxInFlightPerIP = 3

// busyWait is the wait suggested when an attempt is refused only because others are still running.
const busyWait = time.Second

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
	c.n = c.current(now) + 1
	if now.Sub(c.start) >= Window {
		c.start = now
	}
	return c.n
}

// current is the count of the window that now falls in.
func (c *counter) current(now time.Time) int {
	if now.Sub(c.start) >= Window {
		return 0
	}
	return c.n
}

type policyState struct {
	counter
	until    time.Time // locked until
	strikes  int
	lastSeen time.Time
	running  int // attempts started and not yet finished
}

// blocked returns how long the state is locked, or, if the attempts running now could reach limit,
// busyWait.
func (p *policyState) blocked(now time.Time, limit int) time.Duration {
	if wait := p.until.Sub(now); wait > 0 {
		return wait
	}
	if p.current(now)+p.running >= limit {
		return busyWait
	}
	return 0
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

// Outcome is how an attempt ended.
type Outcome int

const (
	// Failed: a wrong password. It counts towards the limits.
	Failed Outcome = iota
	// Succeeded: the right password. The policy's counter for this IP starts over.
	Succeeded
	// Aborted: the attempt couldn't be checked (an error). It doesn't count.
	Aborted
)

// Begin starts an attempt from ip on policy. If it may run, finish must be called exactly once with
// its outcome; for Failed it returns the cooldown that starts, if a limit was reached. Otherwise
// Begin returns how long to wait. An attempt is refused while a cooldown runs, while the IP has
// MaxInFlightPerIP attempts running, and when the attempts running could reach a limit by failing.
func (l *Limiter) Begin(ip, policy string) (finish func(Outcome) time.Duration, wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	st := l.state(ip, now)
	p := st.policy(policy, now)
	wait = max(st.all.blocked(now, l.PerIP), p.blocked(now, l.PerIPAndPolicy))
	if st.all.running >= MaxInFlightPerIP {
		wait = max(wait, busyWait)
	}
	if wait > 0 {
		return nil, roundUp(wait), false
	}
	st.all.running++
	p.running++
	var once sync.Once
	return func(o Outcome) (cooldown time.Duration) {
		once.Do(func() { cooldown = l.finish(ip, policy, o) })
		return cooldown
	}, 0, true
}

// Hit counts an event from ip on policy that needs no check, such as starting a sign-in: it is
// refused during a cooldown, and the event that reaches a limit starts one.
func (l *Limiter) Hit(ip, policy string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	st := l.state(ip, now)
	if wait := max(st.all.until.Sub(now), st.policy(policy, now).until.Sub(now)); wait > 0 {
		return roundUp(wait), false
	}
	l.fail(ip, policy)
	return 0, true
}

// finish ends an attempt Begin started. The state is looked up again: it may have been evicted.
func (l *Limiter) finish(ip, policy string, o Outcome) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.ips[ip]; st != nil {
		st.all.running = max(0, st.all.running-1)
		if p := st.policies[policy]; p != nil {
			p.running = max(0, p.running-1)
		}
	}
	switch o {
	case Failed:
		return l.fail(ip, policy)
	case Succeeded:
		if st := l.ips[ip]; st != nil {
			if p := st.policies[policy]; p != nil {
				*p = policyState{running: p.running, lastSeen: p.lastSeen}
			}
		}
	}
	return 0
}

// fail records a failed attempt. It returns the cooldown that starts now, if a limit was reached.
func (l *Limiter) fail(ip, policy string) time.Duration {
	now := l.Now()
	st := l.state(ip, now)
	p := st.policy(policy, now)
	var wait time.Duration
	if p.add(now) >= l.PerIPAndPolicy {
		wait = max(wait, lock(p, now))
	}
	if st.all.add(now) >= l.PerIP {
		wait = max(wait, lock(&st.all, now))
	}
	return roundUp(wait)
}

// policy returns the state of a policy for this IP, creating it if needed.
func (st *ipState) policy(policy string, now time.Time) *policyState {
	p := st.policies[policy]
	if p == nil {
		if len(st.policies) >= maxPoliciesPerIP {
			evictOldestPolicy(st.policies)
		}
		p = &policyState{}
		st.policies[policy] = p
	}
	p.lastSeen = now
	return p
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
	if now.Sub(st.lastSeen) < Window || now.Sub(st.all.until) < strikeMemory || st.all.running > 0 {
		return false
	}
	for _, p := range st.policies {
		if now.Sub(p.until) < strikeMemory || p.running > 0 {
			return false
		}
	}
	return true
}

func evictOldestPolicy(m map[string]*policyState) {
	var oldest string
	var at time.Time
	for k, p := range m {
		if p.running == 0 && (oldest == "" || p.lastSeen.Before(at)) {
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

// ClientIP returns the address the limits count. It is the TCP peer, unless the peer is one of the
// trusted reverse proxies: then it is the right-most X-Forwarded-For address that isn't one. IPv6
// addresses are grouped by /64 because a single client usually controls a whole /64.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap()
	if isTrusted(addr, trusted) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break // a malformed entry: the proxy's peer is the best known address
			}
			addr = hop.Unmap()
			if !isTrusted(addr, trusted) {
				break
			}
		}
	}
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
