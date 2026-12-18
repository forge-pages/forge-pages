package tlsprovider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3"
	"github.com/mholt/acmez/v3/acme"
	"github.com/miekg/dns"
)

const (
	propagationTimeout = 2 * time.Minute
	propagationPoll    = time.Second
	dnsQueryTimeout    = 3 * time.Second
)

// dnsSolver answers DNS-01 challenges. It wraps CertMagic's DNS01Solver with what that lacks:
//
//   - Challenges for one name don't overlap, including their cleanup and the removal of the project.
//   - Every step talks to the zone's authoritative nameservers. A recursive resolver caches the
//     project wildcard's CNAME for the challenge name and then never shows the TXT record in time.
//   - The TXT record has to be visible on all nameservers. CertMagic is content with one, but the
//     certificate authority may ask any of them.
//   - Records are removed even if the request that created them failed without a clear result.
type dnsSolver struct {
	dns      *DNS
	resolver *net.Resolver
	port     string
	log      *slog.Logger

	mu     sync.Mutex
	active map[string]*dnsChallenge // by challenge name
}

type dnsChallenge struct {
	nameservers []string
	unlock      func()
}

var (
	_ acmez.Solver = (*dnsSolver)(nil)
	_ acmez.Waiter = (*dnsSolver)(nil)
)

// Present implements acmez.Solver.
func (s *dnsSolver) Present(ctx context.Context, challenge acme.Challenge) error {
	name := normalizeName(challenge.DNS01TXTRecordName())
	n, project, err := s.dns.challengeNames(name)
	if err != nil {
		return err
	}
	unlock, err := s.dns.locks.lock(ctx, name)
	if err != nil {
		return err
	}
	// From here on CleanUp releases the lock. The ACME client calls it even if Present fails.
	state := &dnsChallenge{unlock: unlock}
	s.mu.Lock()
	if s.active == nil {
		s.active = map[string]*dnsChallenge{}
	}
	s.active[name] = state
	s.mu.Unlock()

	z, err := s.dns.Zone(ctx)
	if err != nil {
		return err
	}
	if project && !z.routes(n) {
		// The TXT record would hide the operator's wildcard and take the production site down.
		return &Error{msg: fmt.Sprintf("the CNAME records of %s and %s must exist before requesting the certificate", n.project, n.wildcard)}
	}
	if slices.ContainsFunc(z.records[name], isTXT) { // left over from a process that was killed
		if err := s.dns.api.removeTXT(ctx, name); err != nil {
			return err
		}
	}
	if state.nameservers, err = s.nameservers(ctx); err != nil {
		return err
	}
	solver := &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
		DNSProvider: challengeRecords{s.dns}, Resolvers: state.nameservers, TTL: recordTTL,
	}}
	return solver.Present(ctx, challenge)
}

// Wait implements acmez.Waiter. It returns once all nameservers have the TXT record.
func (s *dnsSolver) Wait(ctx context.Context, challenge acme.Challenge) error {
	name := normalizeName(challenge.DNS01TXTRecordName())
	s.mu.Lock()
	state := s.active[name]
	s.mu.Unlock()
	if state == nil {
		return errors.New("the challenge was not presented")
	}
	ctx, cancel := context.WithTimeout(ctx, propagationTimeout)
	defer cancel()
	want := challenge.DNS01KeyAuthorization()
	pending := slices.Clone(state.nameservers)
	for {
		pending = slices.DeleteFunc(pending, func(server string) bool { return hasTXT(ctx, server, name, want) })
		if len(pending) == 0 {
			return nil
		}
		select {
		case <-time.After(propagationPoll):
		case <-ctx.Done():
			return &Error{
				msg: fmt.Sprintf("the TXT record at %s didn't appear on the nameservers %s in time", name, strings.Join(pending, ", ")),
				err: ctx.Err(),
			}
		}
	}
}

// CleanUp implements acmez.Solver.
func (s *dnsSolver) CleanUp(ctx context.Context, challenge acme.Challenge) error {
	name := normalizeName(challenge.DNS01TXTRecordName())
	s.mu.Lock()
	state := s.active[name]
	delete(s.active, name)
	s.mu.Unlock()
	if state == nil {
		return nil
	}
	defer state.unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), challengeCleanupTimeout)
	defer cancel()
	err := s.dns.removeChallenge(ctx, name)
	if err != nil {
		// The next challenge for this name and the removal of the project both try again.
		s.log.WarnContext(ctx, "could not remove the ACME challenge record", "name", name, "error", safe(err, time.Now()))
	}
	return err
}

// nameservers returns the addresses of the zone's authoritative nameservers that respond.
func (s *dnsSolver) nameservers(ctx context.Context) ([]string, error) {
	zone := s.dns.api.zone
	records, err := s.resolver.LookupNS(ctx, zone+".")
	if err != nil && len(records) == 0 {
		return nil, &Error{msg: clean(fmt.Sprintf("looking up the nameservers of %s: %v", zone, err)), err: err}
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []string
	)
	for _, ns := range records {
		wg.Go(func() {
			for _, addr := range s.addresses(ctx, ns.Host) {
				server := net.JoinHostPort(addr.Unmap().String(), s.port)
				if servesZone(ctx, server, zone) {
					mu.Lock()
					out = append(out, server)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if len(out) == 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, &Error{msg: "no authoritative nameserver of " + zone + " responds"}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// addresses resolves a nameserver. Containers often have no IPv6 route, so IPv4 is preferred.
func (s *dnsSolver) addresses(ctx context.Context, host string) []netip.Addr {
	for _, network := range []string{"ip4", "ip6"} {
		if addrs, err := s.resolver.LookupNetIP(ctx, network, host); err == nil && len(addrs) > 0 {
			return addrs
		}
	}
	return nil
}

func servesZone(ctx context.Context, server, zone string) bool {
	r, err := queryDNS(ctx, server, zone, dns.TypeSOA)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(r.Answer, func(rr dns.RR) bool {
		return rr.Header().Rrtype == dns.TypeSOA && normalizeName(rr.Header().Name) == zone
	})
}

func hasTXT(ctx context.Context, server, name, want string) bool {
	r, err := queryDNS(ctx, server, name, dns.TypeTXT)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(r.Answer, func(rr dns.RR) bool {
		txt, ok := rr.(*dns.TXT)
		return ok && normalizeName(txt.Hdr.Name) == name && strings.Join(txt.Txt, "") == want
	})
}

func queryDNS(ctx context.Context, server, name string, recordType uint16) (*dns.Msg, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), recordType)
	m.RecursionDesired = false
	m.SetEdns0(1232, false)
	var last error
	for _, network := range []string{"udp", "tcp"} {
		client := &dns.Client{Net: network, Timeout: dnsQueryTimeout}
		r, _, err := client.ExchangeContext(ctx, m, server)
		if err == nil && !r.Truncated {
			return r, nil
		}
		last = errors.Join(err, ctx.Err())
	}
	if last == nil {
		last = errors.New("truncated response")
	}
	return nil, last
}
