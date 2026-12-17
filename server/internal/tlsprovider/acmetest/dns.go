package acmetest

import (
	"context"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// recordTTL is how long the caching resolver keeps an answer, also a negative one. No test lasts
// that long.
const recordTTL = 600

// Nameservers are the authoritative nameservers of the zone, ns1 on 127.0.0.1 and ns2 on ::1. A
// machine without IPv6 has only the first.
type Nameservers struct {
	Port  string   // the same for all
	Addrs []string // host:port

	zone *Porkbun

	mu      sync.Mutex
	lag     map[string]time.Duration // by address
	outside map[string]string        // A records of names in other zones
}

func newNameservers(t testing.TB, zone *Porkbun) *Nameservers {
	t.Helper()
	n := &Nameservers{zone: zone, lag: map[string]time.Duration{}, outside: map[string]string{}}
	handler := func(addr string) dns.HandlerFunc {
		return func(w dns.ResponseWriter, q *dns.Msg) {
			n.mu.Lock()
			lag := n.lag[addr]
			n.mu.Unlock()
			_ = w.WriteMsg(n.answer(q, lag))
		}
	}
	first := serveDNS(t, "127.0.0.1:0", handler)
	_, n.Port, _ = net.SplitHostPort(first)
	n.Addrs = []string{first}
	if second := net.JoinHostPort("::1", n.Port); tryDNS(t, second, handler(second)) {
		n.Addrs = append(n.Addrs, second)
	}
	return n
}

// Lag delays changes of the zone on one nameserver.
func (n *Nameservers) Lag(addr string, d time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lag[addr] = d
}

// AddHost gives a name outside the zone the loopback address, like a custom domain that points here.
func (n *Nameservers) AddHost(name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.outside[name] = "127.0.0.1"
}

// answer responds for the zone as RFC 1034 and RFC 4592 ask for.
func (n *Nameservers) answer(q *dns.Msg, lag time.Duration) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(q)
	if len(q.Question) != 1 {
		m.Rcode = dns.RcodeFormatError
		return m
	}
	name, kind := strings.ToLower(strings.TrimSuffix(q.Question[0].Name, ".")), q.Question[0].Qtype
	zone := n.zone.zone
	if name != zone && !strings.HasSuffix(name, "."+zone) {
		m.Rcode = dns.RcodeRefused
		return m
	}
	m.Authoritative = true
	records := n.records(lag)
	for range 8 { // CNAMEs to follow
		found, exists := lookup(records, zone, name)
		if !exists {
			m.Rcode = dns.RcodeNameError
			break
		}
		next := ""
		for _, r := range found {
			rr := r.rr(name)
			if rr == nil {
				continue
			}
			if rr.Header().Rrtype == kind {
				m.Answer = append(m.Answer, rr)
			} else if c, ok := rr.(*dns.CNAME); ok {
				m.Answer = append(m.Answer, rr)
				next = strings.TrimSuffix(c.Target, ".")
			}
		}
		if next == "" || next != zone && !strings.HasSuffix(next, "."+zone) {
			break
		}
		name = next
	}
	if len(m.Answer) == 0 {
		m.Ns = append(m.Ns, record{kind: "SOA"}.rr(zone))
	}
	return m
}

func (n *Nameservers) records(lag time.Duration) map[string][]record {
	out := map[string][]record{}
	zone := n.zone.zone
	list := append(n.zone.visible(lag), record{name: zone, kind: "SOA"},
		record{name: zone, kind: "NS", content: "ns1." + zone}, record{name: "ns1." + zone, kind: "A", content: "127.0.0.1"})
	if len(n.Addrs) > 1 {
		list = append(list, record{name: zone, kind: "NS", content: "ns2." + zone}, record{name: "ns2." + zone, kind: "AAAA", content: "::1"})
	}
	for _, r := range list {
		out[r.name] = append(out[r.name], r)
	}
	return out
}

// lookup finds the records that answer for name. A name exists if it or a name below it has
// records. If it doesn't, the wildcard of its closest existing ancestor answers, and only that one.
func lookup(records map[string][]record, zone, name string) (found []record, exists bool) {
	has := func(name string) bool {
		return name == zone || slices.ContainsFunc(slices.Collect(maps.Keys(records)), func(n string) bool {
			return n == name || strings.HasSuffix(n, "."+name)
		})
	}
	if has(name) {
		return records[name], true
	}
	for {
		_, name, _ = strings.Cut(name, ".")
		if has(name) {
			found, exists = records["*."+name]
			return found, exists
		}
	}
}

func (r record) rr(owner string) dns.RR {
	h := dns.RR_Header{Name: dns.Fqdn(owner), Class: dns.ClassINET, Ttl: recordTTL, Rrtype: dns.StringToType[r.kind]}
	switch r.kind {
	case "A":
		return &dns.A{Hdr: h, A: net.ParseIP(r.content)}
	case "AAAA":
		return &dns.AAAA{Hdr: h, AAAA: net.ParseIP(r.content)}
	case "CNAME":
		return &dns.CNAME{Hdr: h, Target: dns.Fqdn(r.content)}
	case "TXT":
		return &dns.TXT{Hdr: h, Txt: []string{r.content}}
	case "NS":
		return &dns.NS{Hdr: h, Ns: dns.Fqdn(r.content)}
	case "SOA":
		return &dns.SOA{Hdr: h, Ns: "ns1." + dns.Fqdn(owner), Mbox: "hostmaster." + dns.Fqdn(owner), Serial: 1, Refresh: 600, Retry: 600, Expire: 600, Minttl: recordTTL}
	}
	return nil
}

// resolver is a recursive resolver. With a cache it keeps every answer, also that a name or a type
// doesn't exist.
type resolver struct {
	addr  string
	zone  *Nameservers
	mu    sync.Mutex
	cache map[dns.Question]*dns.Msg // nil without a cache
}

func newResolver(t testing.TB, zone *Nameservers, caching bool) *resolver {
	r := &resolver{zone: zone}
	if caching {
		r.cache = map[dns.Question]*dns.Msg{}
	}
	r.addr = serveDNS(t, "127.0.0.1:0", func(string) dns.HandlerFunc { return r.serve })
	return r
}

func (r *resolver) serve(w dns.ResponseWriter, q *dns.Msg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(q.Question) == 1 && r.cache != nil {
		if hit := r.cache[q.Question[0]]; hit != nil {
			m := hit.Copy()
			m.SetReply(q)
			m.Rcode, m.RecursionAvailable = hit.Rcode, true
			_ = w.WriteMsg(m)
			return
		}
	}
	m := r.zone.answer(q, 0)
	if m.Rcode == dns.RcodeRefused {
		m = r.foreign(q)
	}
	m.Authoritative, m.RecursionAvailable = false, true
	if len(q.Question) == 1 && r.cache != nil {
		r.cache[q.Question[0]] = m.Copy()
	}
	_ = w.WriteMsg(m)
}

func (r *resolver) foreign(q *dns.Msg) *dns.Msg {
	m := new(dns.Msg)
	m.SetReply(q)
	r.zone.mu.Lock()
	defer r.zone.mu.Unlock()
	name := strings.ToLower(strings.TrimSuffix(q.Question[0].Name, "."))
	switch addr, ok := r.zone.outside[name]; {
	case !ok:
		m.Rcode = dns.RcodeNameError
	case q.Question[0].Qtype == dns.TypeA:
		m.Answer = []dns.RR{record{kind: "A", content: addr}.rr(name)}
	}
	return m
}

// serveDNS answers on UDP and TCP at the same address until the test ends.
func serveDNS(t testing.TB, addr string, handler func(addr string) dns.HandlerFunc) string {
	t.Helper()
	for range 20 { // the TCP port may be taken while the UDP port is free
		l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		bound := l.Addr().String()
		_ = l.Close()
		if tryDNS(t, bound, handler(bound)) {
			return bound
		}
	}
	t.Fatal("no free port for a DNS server")
	return ""
}

func tryDNS(t testing.TB, addr string, handler dns.Handler) bool {
	pc, err := (&net.ListenConfig{}).ListenPacket(context.Background(), "udp", addr)
	if err != nil {
		return false
	}
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		_ = pc.Close()
		return false
	}
	for _, s := range []*dns.Server{{PacketConn: pc, Handler: handler}, {Listener: l, Handler: handler}} {
		started := make(chan struct{})
		s.NotifyStartedFunc = func() { close(started) }
		go func() { _ = s.ActivateAndServe() }()
		<-started
		t.Cleanup(func() { _ = s.Shutdown() })
	}
	return true
}
