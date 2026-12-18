// Package domains verifies custom domains via DNS and rechecks them periodically (spec 4.3).
package domains

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Resolver is the subset of net.Resolver used for verification (tests inject a fake).
type Resolver interface {
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// TLS reports which custom domains have a usable certificate and learns about changed claims.
type TLS interface {
	// Ready reports whether a currently valid certificate for the domain is loaded. It says nothing
	// about who owns the domain.
	Ready(domain string) bool
	// Changed asks for a new look at the verified claims. It doesn't block.
	Changed()
}

// Service verifies domains and decides which of them serve.
type Service struct {
	Store    *store.Store
	Cfg      *config.Server
	Resolver Resolver
	TLS      TLS // nil when the server manages no certificates (local HTTP): a verified domain is ready
	Log      *slog.Logger
	Now      func() time.Time
}

// ProjectHost is the production host a CNAME must point at.
func (s *Service) ProjectHost(p db.Project) string { return hosts.Site(p.Name, 0, s.Cfg.BaseDomain) }

// Status is a domain's verification state for the API.
type Status struct {
	Domain string
	// Primary marks the active primary domain or, while there is none, the configured one.
	Primary       bool
	Verified      bool
	VerifiedAt    *int64
	LastCheckedAt *int64
	FailingSince  *int64
	LastError     string
	// NeedsTXT and NeedsRouting tell which DNS records the last check found missing or wrong.
	NeedsTXT     bool
	NeedsRouting bool
	CNAMETarget  string
	TXTRecord    string
	TXTValue     string
}

// Statuses describes all of a project's domain claims.
func (s *Service) Statuses(ctx context.Context, p db.Project, claims []db.Domain) []Status {
	primary, active := s.Primary(ctx, claims)
	out := make([]Status, len(claims))
	for i, d := range claims {
		out[i] = s.statusOf(p, d)
		out[i].Primary = d.ID == primary.ID || !active && d.Position == 0
	}
	return out
}

// statusOf describes a domain claim, except for Primary, which depends on the project's other claims.
func (s *Service) statusOf(p db.Project, d db.Domain) Status {
	return Status{
		Domain: d.Domain, Verified: d.Verified == 1, VerifiedAt: d.VerifiedAt,
		LastCheckedAt: d.LastCheckedAt, FailingSince: d.FailingSince, LastError: d.LastError,
		NeedsTXT: d.NeedsTxt == 1, NeedsRouting: d.NeedsRouting == 1,
		CNAMETarget: s.ProjectHost(p), TXTRecord: "_forge-pages." + d.Domain, TXTValue: d.Challenge,
	}
}

// Apply reconciles the project's domain claims with the repo config's domains on a production
// deploy (ADR-0010): listed domains keep their claim, new ones are claimed, unlisted ones are
// released, and a domain's position is its index in the list (0 = primary). A domain that can't
// be claimed is skipped with a note; the others still apply. It returns human-readable notes.
func (s *Service) Apply(ctx context.Context, p db.Project, domains []string, beforeDNS func()) ([]string, error) {
	var notes []string
	want := map[string]int64{} // domain → position
	for i, domain := range domains {
		switch {
		case hosts.UnderBase(domain, s.Cfg.BaseDomain):
			notes = append(notes, fmt.Sprintf("domain %s ignored: it is under the base domain", domain))
		case len(want) >= s.Cfg.Domains.MaxPerProject:
			notes = append(notes, fmt.Sprintf("domain %s ignored: a project can have at most %d custom domains", domain, s.Cfg.Domains.MaxPerProject))
		default:
			if other, err := s.Store.GetVerifiedDomain(ctx, domain); err == nil && other.ProjectID != p.ID {
				notes = append(notes, fmt.Sprintf("domain %s is already verified by another project; it was not claimed", domain))
				continue
			} else if err != nil && !store.IsNotFound(err) {
				return nil, err
			}
			want[domain] = int64(i)
		}
	}

	before, err := s.Store.ListProjectDomains(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	ready := map[string]bool{} // not asked inside the transaction, which blocks every other writer
	for _, d := range before {
		ready[d.Domain] = s.Ready(d.Domain)
	}

	var claims []db.Domain
	changed := false
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		cur, err := q.ListProjectDomains(ctx, p.ID)
		if err != nil {
			return err
		}
		if err := retainPrimary(ctx, q, p.ID, cur, want, func(domain string) bool { return ready[domain] }); err != nil {
			return err
		}
		have := map[string]bool{}
		for _, d := range cur {
			pos, ok := want[d.Domain]
			if !ok {
				if err := store.ReleaseDomain(ctx, q, d, s.Now().Unix()); err != nil {
					return err
				}
				changed = true
				s.Log.Info("custom domain removed", "project", p.Name, "domain", d.Domain)
				notes = append(notes, fmt.Sprintf("custom domain %s removed", d.Domain))
				continue
			}
			have[d.Domain] = true
			if d.Position != pos {
				if err := q.SetDomainPosition(ctx, db.SetDomainPositionParams{Position: pos, ID: d.ID}); err != nil {
					return err
				}
				d.Position = pos
				changed = true
			}
			claims = append(claims, d)
		}
		for _, domain := range domains {
			pos, ok := want[domain]
			if !ok || have[domain] {
				continue
			}
			d, err := q.ClaimDomain(ctx, db.ClaimDomainParams{
				ProjectID: p.ID, Domain: domain, Position: pos, CreatedAt: s.Now().Unix(), Challenge: secretbox.RandomID(16),
			})
			if err != nil {
				return err
			}
			claims = append(claims, d)
			changed = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.changed()
	}
	if beforeDNS != nil {
		beforeDNS()
	}
	slices.SortFunc(claims, func(a, b db.Domain) int { return int(a.Position - b.Position) })

	for _, d := range claims {
		if ctx.Err() != nil {
			return notes, ctx.Err()
		}
		notes = append(notes, s.checkOnDeploy(ctx, p, d))
	}
	return notes, nil
}

// checkOnDeploy gives each claim its own time budget. A timeout or a replaced claim
// must not discard earlier warnings or prevent the remaining checks.
func (s *Service) checkOnDeploy(ctx context.Context, p db.Project, claim db.Domain) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d, err := s.Check(ctx, p, claim)
	if err != nil {
		s.Log.Warn("domain check failed", "project", p.Name, "domain", claim.Domain, "err", err)
		return fmt.Sprintf("could not check DNS for %s; retry with git pages domain recheck %s %s", claim.Domain, p.Name, claim.Domain)
	}
	if d.Verified == 1 && d.FailingSince == nil {
		if !s.Ready(d.Domain) {
			return fmt.Sprintf("custom domain %s is verified; it serves once its TLS certificate is issued", d.Domain)
		}
		return fmt.Sprintf("custom domain %s is verified", d.Domain)
	}
	return s.dnsFailureNote(ctx, p, d)
}

// dnsCheck is the outcome of checking a claim's DNS records. The TXT record and the routing are
// checked independently, so the result names every record the user still has to fix.
type dnsCheck struct {
	needsTXT, needsRouting bool
	problems               []string
}

func (c dnsCheck) err() error {
	if len(c.problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(c.problems, "; "))
}

// dnsFailureNote describes the failed check and which DNS records to add or fix.
func (s *Service) dnsFailureNote(ctx context.Context, p db.Project, d db.Domain) string {
	st := s.statusOf(p, d)
	state := "is not verified yet"
	switch {
	case d.Verified == 1 && !s.Ready(d.Domain):
		state = "has no TLS certificate yet and its DNS check failed"
	case d.Verified == 1:
		state = "is active but DNS check failed"
	}
	note := fmt.Sprintf("custom domain %s %s: %s.", d.Domain, state, d.LastError)
	if st.NeedsTXT {
		note += fmt.Sprintf(" Add TXT %s = %q.", st.TXTRecord, st.TXTValue)
	}
	if st.NeedsRouting {
		note += " " + apitypes.RoutingStep(d.Domain, st.CNAMETarget, s.ServerAddresses(ctx))
	}
	return note
}

// verify checks DNS for a domain claim without touching the database.
func (s *Service) verify(ctx context.Context, p db.Project, d db.Domain) dnsCheck {
	var c dnsCheck
	r := s.Resolver
	domain := d.Domain
	if txts, err := r.LookupTXT(ctx, "_forge-pages."+domain); err != nil || !slices.Contains(txts, d.Challenge) {
		c.needsTXT = true
		c.problems = append(c.problems, fmt.Sprintf("TXT record _forge-pages.%s is missing or has another value", domain))
	}
	if cname, err := r.LookupCNAME(ctx, domain); err == nil && strings.EqualFold(strings.TrimSuffix(cname, "."), s.ProjectHost(p)) {
		return c
	}
	addrs, err := r.LookupIPAddr(ctx, domain)
	if err != nil || len(addrs) == 0 {
		c.needsRouting = true
		c.problems = append(c.problems, fmt.Sprintf("%s has no A/AAAA records", domain))
		return c
	}
	server, err := s.serverAddrs(ctx)
	if err != nil {
		// The operator's problem, not a record the user can fix.
		c.problems = append(c.problems, err.Error())
		return c
	}
	for _, a := range addrs {
		if !slices.ContainsFunc(server, func(ip net.IP) bool { return ip.Equal(a.IP) }) {
			c.needsRouting = true
			c.problems = append(c.problems, fmt.Sprintf("%s points at %s, which is not this server", domain, a.IP))
			return c
		}
	}
	return c
}

// ServerAddresses are the IPs that custom domains' A/AAAA records must point at, or nil when they
// can't be determined.
func (s *Service) ServerAddresses(ctx context.Context) []string {
	ips, err := s.serverAddrs(ctx)
	if err != nil {
		return nil
	}
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.String()
	}
	return out
}

func (s *Service) serverAddrs(ctx context.Context) ([]net.IP, error) {
	var out []net.IP
	for _, a := range s.Cfg.Domains.ServerAddresses {
		out = append(out, net.ParseIP(a))
	}
	if len(out) > 0 {
		return out, nil
	}
	addrs, err := s.Resolver.LookupIPAddr(ctx, s.Cfg.BaseDomain)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("can't resolve the server's own address (%s); set domains.server_addresses", s.Cfg.BaseDomain)
	}
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

// Check verifies a claim and records the result. The first project to verify a domain owns it.
func (s *Service) Check(ctx context.Context, p db.Project, d db.Domain) (db.Domain, error) {
	now := s.Now().Unix()
	c := s.verify(ctx, p, d)
	verr := c.err()
	if verr == nil {
		if other, err := s.Store.GetVerifiedDomain(ctx, d.Domain); err == nil && other.ProjectID != p.ID {
			verr = errors.New("already verified by another project")
		}
	}
	if verr == nil {
		updated, err := s.Store.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge})
		if err == nil && d.Verified == 0 {
			s.changed()
		}
		if !store.IsUniqueViolation(err) {
			return updated, domainCheckError(err)
		}
		verr = errors.New("already verified by another project")
	}
	updated, err := s.Store.MarkDomainFailing(ctx, db.MarkDomainFailingParams{
		LastCheckedAt: &now, FailingSince: &now, LastError: verr.Error(),
		NeedsTxt: boolInt(c.needsTXT), NeedsRouting: boolInt(c.needsRouting), Challenge: d.Challenge,
	})
	return updated, domainCheckError(err)
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func domainCheckError(err error) error {
	if store.IsNotFound(err) {
		return apierr.Conflict("domain_claim_changed", "the domain claim changed during verification")
	}
	return err
}

// Recheck verifies a project's domains now: all of them, or only domain when it is set. It
// returns nil when there is nothing to check.
func (s *Service) Recheck(ctx context.Context, p db.Project, domain string) ([]Status, error) {
	ds, err := s.Store.ListProjectDomains(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	checked := make([]bool, len(ds))
	for i, d := range ds {
		if domain != "" && d.Domain != domain {
			continue
		}
		if ds[i], err = s.Check(ctx, p, d); err != nil {
			return nil, err
		}
		checked[i] = true
	}
	var out []Status
	for i, st := range s.Statuses(ctx, p, ds) {
		if checked[i] {
			out = append(out, st)
		}
	}
	return out, nil
}

// RecheckAll rechecks every domain and detaches those failing for longer than detach_after.
func (s *Service) RecheckAll(ctx context.Context) {
	ds, err := s.Store.ListDomains(ctx)
	if err != nil {
		s.Log.Error("domain recheck", "err", err)
		return
	}
	// A finished change of primary is recorded even if nobody visited the site since.
	byProject := map[int64][]db.Domain{}
	for _, d := range ds {
		byProject[d.ProjectID] = append(byProject[d.ProjectID], d)
	}
	for _, claims := range byProject {
		s.Primary(ctx, claims)
	}
	for _, claim := range ds {
		p, err := s.Store.GetProject(ctx, claim.ProjectID)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		d, err := s.Check(cctx, p, claim)
		cancel()
		if err != nil {
			s.Log.Warn("domain check failed", "domain", claim.Domain, "err", err)
			continue
		}
		cutoff := s.Now().Add(-s.Cfg.Domains.DetachAfter.D()).Unix()
		if d.FailingSince == nil || *d.FailingSince > cutoff {
			continue
		}
		var detached bool
		err = s.Store.Tx(ctx, func(q *db.Queries) (err error) {
			detached, err = store.DetachDomain(ctx, q, d.Challenge, cutoff, s.Now().Unix())
			return err
		})
		switch {
		case err != nil:
			s.Log.Error("detaching custom domain", "domain", d.Domain, "project", p.Name, "err", err)
		case detached:
			s.Log.Warn("detached custom domain: verification failing", "domain", d.Domain, "project", p.Name, "since", time.Unix(*d.FailingSince, 0).UTC())
			s.changed()
		}
	}
}
