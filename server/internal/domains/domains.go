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
	"github.com/forge-pages/forge-pages/server/internal/config"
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

// Service verifies domains.
type Service struct {
	Store    *store.Store
	Cfg      *config.Server
	Resolver Resolver
	Log      *slog.Logger
	Now      func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) resolver() Resolver {
	if s.Resolver != nil {
		return s.Resolver
	}
	return net.DefaultResolver
}

// ProjectHost is the production host a CNAME must point at.
func (s *Service) ProjectHost(p db.Project) string { return p.Name + "." + s.Cfg.BaseDomain }

// Status is a domain's verification state for the API.
type Status struct {
	Domain        string `json:"domain"`
	Verified      bool   `json:"verified"`
	VerifiedAt    *int64 `json:"verified_at,omitempty"`
	LastCheckedAt *int64 `json:"last_checked_at,omitempty"`
	FailingSince  *int64 `json:"failing_since,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	CNAMETarget   string `json:"cname_target"`
	TXTRecord     string `json:"txt_record"`
	TXTValue      string `json:"txt_value"`
}

// StatusOf describes a domain claim.
func (s *Service) StatusOf(p db.Project, d db.Domain) Status {
	return Status{
		Domain: d.Domain, Verified: d.Verified == 1, VerifiedAt: d.VerifiedAt, LastCheckedAt: d.LastCheckedAt,
		FailingSince: d.FailingSince, LastError: d.LastError,
		CNAMETarget: s.ProjectHost(p), TXTRecord: "_forge-pages." + d.Domain, TXTValue: d.Challenge,
	}
}

// Apply applies the repo config's domain on a production deploy. It returns a human-readable note.
func (s *Service) Apply(ctx context.Context, p db.Project, domain string) (string, error) {
	cur, err := s.Store.GetProjectDomain(ctx, p.ID)
	hasCur := err == nil
	if err != nil && !store.IsNotFound(err) {
		return "", err
	}
	if domain == "" {
		if hasCur {
			s.Log.Info("custom domain removed", "project", p.Name, "domain", cur.Domain)
			return fmt.Sprintf("custom domain %s removed", cur.Domain), s.Store.DeleteProjectDomain(ctx, p.ID)
		}
		return "", nil
	}
	if strings.HasSuffix(domain, "."+s.Cfg.BaseDomain) || domain == s.Cfg.BaseDomain {
		return fmt.Sprintf("domain %s ignored: it is under the base domain", domain), nil
	}
	if other, err := s.Store.GetVerifiedDomain(ctx, domain); err == nil && other.ProjectID != p.ID {
		return fmt.Sprintf("domain %s is already verified by another project; it was not claimed", domain), nil
	}
	if !hasCur || cur.Domain != domain {
		if cur, err = s.Store.ClaimDomain(ctx, db.ClaimDomainParams{
			ProjectID: p.ID, Domain: domain, CreatedAt: s.now().Unix(), Challenge: secretbox.RandomID(16),
		}); err != nil {
			return "", err
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d, err := s.Check(cctx, p, cur)
	if err != nil {
		return "", err
	}
	if d.Verified == 1 {
		return fmt.Sprintf("custom domain %s is verified", domain), nil
	}
	st := s.StatusOf(p, d)
	return fmt.Sprintf("custom domain %s is not verified yet (%s). Add TXT %s = %q and point %s at %s with a CNAME, or at this server with A/AAAA records.",
		domain, d.LastError, st.TXTRecord, st.TXTValue, domain, st.CNAMETarget), nil
}

// verify checks DNS for a domain claim without touching the database.
func (s *Service) verify(ctx context.Context, p db.Project, d db.Domain) error {
	r := s.resolver()
	want := s.ProjectHost(p)
	domain := d.Domain
	cname, err := r.LookupCNAME(ctx, domain)
	pointsToProject := err == nil && strings.EqualFold(strings.TrimSuffix(cname, "."), want)
	if d.LegacyProof == 1 && pointsToProject {
		return nil
	}
	txts, err := r.LookupTXT(ctx, "_forge-pages."+domain)
	validTXT := err == nil && slices.Contains(txts, d.Challenge)
	if !validTXT && d.LegacyProof == 1 {
		var dnsErr *net.DNSError
		if (err == nil && len(txts) == 0) || (errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
			txts, err = r.LookupTXT(ctx, "_git-pages."+domain)
		}
		validTXT = err == nil && slices.Contains(txts, p.Name)
	}
	if !validTXT {
		return fmt.Errorf("no TXT _forge-pages.%s = %q", domain, d.Challenge)
	}
	if pointsToProject {
		return nil
	}
	addrs, err := r.LookupIPAddr(ctx, domain)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("TXT record found, but %s has no A/AAAA records", domain)
	}
	server, err := s.serverAddrs(ctx)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if !slices.ContainsFunc(server, func(ip net.IP) bool { return ip.Equal(a.IP) }) {
			return fmt.Errorf("TXT record found, but %s points at %s, which is not this server", domain, a.IP)
		}
	}
	return nil
}

func (s *Service) serverAddrs(ctx context.Context) ([]net.IP, error) {
	var out []net.IP
	for _, a := range s.Cfg.Domains.ServerAddresses {
		out = append(out, net.ParseIP(a))
	}
	if len(out) > 0 {
		return out, nil
	}
	addrs, err := s.resolver().LookupIPAddr(ctx, s.Cfg.BaseDomain)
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
	now := s.now().Unix()
	verr := s.verify(ctx, p, d)
	if verr == nil {
		if other, err := s.Store.GetVerifiedDomain(ctx, d.Domain); err == nil && other.ProjectID != p.ID {
			verr = errors.New("already verified by another project")
		}
	}
	if verr == nil {
		updated, err := s.Store.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: &now, LastCheckedAt: &now, Challenge: d.Challenge})
		if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
			return updated, domainCheckError(err)
		}
		verr = errors.New("already verified by another project")
	}
	updated, err := s.Store.MarkDomainFailing(ctx, db.MarkDomainFailingParams{
		LastCheckedAt: &now, FailingSince: &now, LastError: verr.Error(), Challenge: d.Challenge,
	})
	return updated, domainCheckError(err)
}

func domainCheckError(err error) error {
	if store.IsNotFound(err) {
		return apierr.Conflict("domain_claim_changed", "the domain claim changed during verification")
	}
	return err
}

// Recheck verifies one project's domain now.
func (s *Service) Recheck(ctx context.Context, p db.Project) (*Status, error) {
	d, err := s.Store.GetProjectDomain(ctx, p.ID)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d, err = s.Check(ctx, p, d); err != nil {
		return nil, err
	}
	st := s.StatusOf(p, d)
	return &st, nil
}

// RecheckAll rechecks every domain and detaches those failing for longer than detach_after.
func (s *Service) RecheckAll(ctx context.Context) {
	ds, err := s.Store.ListDomains(ctx)
	if err != nil {
		s.Log.Error("domain recheck", "err", err)
		return
	}
	for _, d := range ds {
		p, err := s.Store.GetProject(ctx, d.ProjectID)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		d, err = s.Check(cctx, p, d)
		cancel()
		if err != nil {
			s.Log.Warn("domain check failed", "domain", d.Domain, "err", err)
			continue
		}
		cutoff := s.now().Add(-s.Cfg.Domains.DetachAfter.D()).Unix()
		if d.FailingSince != nil && *d.FailingSince <= cutoff {
			s.Log.Warn("detaching custom domain: verification failing", "domain", d.Domain, "project", p.Name, "since", time.Unix(*d.FailingSince, 0).UTC())
			_ = s.Store.DeleteDomain(ctx, db.DeleteDomainParams{Challenge: d.Challenge, FailingSince: &cutoff})
		}
	}
}
