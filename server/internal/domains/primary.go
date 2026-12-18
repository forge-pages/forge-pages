package domains

import (
	"context"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Ready reports whether TLS allows a domain to serve. Ownership is a separate question: only a
// verified claim may serve.
func (s *Service) Ready(domain string) bool { return s.TLS == nil || s.TLS.Ready(domain) }

func (s *Service) changed() {
	if s.TLS != nil {
		s.TLS.Changed()
	}
}

// Primary returns the active primary among a project's claims: the domain that is the production
// URL and that the project's other domains redirect to (spec 4.3). That is the configured primary
// (position 0) or, until it is ready, the retained previous one. ok is false when neither is
// verified and ready. An arbitrary alias is never promoted.
//
// The claims may be all of the project's or just its ListPrimaryCandidates.
func (s *Service) Primary(ctx context.Context, claims []db.Domain) (primary db.Domain, ok bool) {
	primary, ok = activePrimary(claims, s.Ready)
	if !ok || primary.Position != 0 {
		return primary, ok
	}
	for _, d := range claims {
		if d.RetainedPrimary == 1 {
			// The change of primary is complete. From now on the previous primary is an ordinary alias
			// that must not take over when the configured one expires.
			if err := s.Store.FinishPrimaryTransition(ctx, primary.Challenge); err != nil {
				s.Log.Warn("recording the new primary domain", "domain", primary.Domain, "err", err)
			}
			break
		}
	}
	return primary, ok
}

// ActivePrimary looks up a project's active primary, see Primary.
func (s *Service) ActivePrimary(ctx context.Context, projectID int64) (primary db.Domain, ok bool, err error) {
	claims, err := s.Store.ListPrimaryCandidates(ctx, projectID)
	if err != nil {
		return primary, false, err
	}
	primary, ok = s.Primary(ctx, claims)
	return primary, ok, nil
}

func activePrimary(claims []db.Domain, ready func(domain string) bool) (primary db.Domain, ok bool) {
	for _, d := range claims {
		if d.Verified != 1 || d.Position != 0 && d.RetainedPrimary != 1 || !ready(d.Domain) {
			continue
		}
		if d.Position == 0 {
			return d, true
		}
		primary, ok = d, true
	}
	return primary, ok
}

// retainPrimary decides which of the project's current claims stays the primary until the first
// domain of the new list is ready. want maps the new list's domains to their positions.
func retainPrimary(ctx context.Context, q *db.Queries, projectID int64, claims []db.Domain, want map[string]int64, ready func(domain string) bool) error {
	candidate, active := activePrimary(claims, ready)
	var stored, retained string // challenges
	for _, d := range claims {
		if d.RetainedPrimary == 1 {
			stored = d.Challenge
			if !active {
				// Nothing is active right now, e.g. its certificate expired. Keep waiting for it.
				candidate = d
			}
		}
	}
	if pos, listed := want[candidate.Domain]; listed && pos != 0 {
		retained = candidate.Challenge
	}
	if retained == stored {
		return nil
	}
	return q.RetainPrimary(ctx, db.RetainPrimaryParams{Challenge: retained, ProjectID: projectID})
}
