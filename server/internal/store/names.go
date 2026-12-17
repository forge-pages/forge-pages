package store

import (
	"context"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Kinds of tls_cleanups rows.
const (
	CleanupProject = "project" // name is a project label
	CleanupDomain  = "domain"  // name is a custom domain
)

// Kinds of ListDesiredCertificates rows.
const (
	CertificatePreview   = "preview"   // a project's preview wildcard
	CertificateCandidate = "candidate" // the preview wildcard of a name a project is being renamed to
	CertificateDomain    = "domain"    // a verified custom domain
)

// The functions below release names. Each takes the queries of the caller's transaction, so the
// cleanup is queued together with the change that drops the last reference to the name.

// ReserveName reserves a name for renaming a project and returns a new token for the attempt. A
// project has one reservation: an earlier attempt for the same name hands over its reservation and
// the resources it created, and one for another name is released. A name that another project holds
// is a unique violation (see IsUniqueViolation).
func ReserveName(ctx context.Context, q *db.Queries, projectID int64, name string, now int64) (db.NameReservation, error) {
	cur, err := q.GetReservationByProject(ctx, projectID)
	switch {
	case err == nil && cur.Name == name:
		return q.TakeOverReservation(ctx, db.TakeOverReservationParams{ProjectID: projectID, Name: name})
	case err == nil:
		if err := ReleaseReservation(ctx, q, cur.Token, now); err != nil {
			return db.NameReservation{}, err
		}
	case !IsNotFound(err):
		return db.NameReservation{}, err
	}
	return q.CreateReservation(ctx, db.CreateReservationParams{Name: name, ProjectID: projectID, CreatedAt: now})
}

// ReleaseReservation gives up a rename and queues the cleanup of what it created. A token that
// another attempt took over changes nothing.
func ReleaseReservation(ctx context.Context, q *db.Queries, token string, now int64) error {
	if err := q.QueueReservationCleanup(ctx, db.QueueReservationCleanupParams{Now: now, Token: token}); err != nil {
		return err
	}
	_, err := q.DeleteReservation(ctx, token)
	return err
}

// CommitRename binds a reserved name to its project and queues the cleanup of the old name. The
// error is ErrNotFound when the attempt no longer holds the reservation.
func CommitRename(ctx context.Context, q *db.Queries, token string, now int64) (db.Project, error) {
	r, err := q.GetReservation(ctx, token)
	if err != nil {
		return db.Project{}, err
	}
	if err := q.QueueProjectCleanup(ctx, db.QueueProjectCleanupParams{Now: now, ProjectID: r.ProjectID}); err != nil {
		return db.Project{}, err
	}
	p, err := q.BindReservedName(ctx, db.BindReservedNameParams{Name: r.Name, NamesChecked: r.NamesChecked, UpdatedAt: now, ID: r.ProjectID})
	if err != nil {
		return db.Project{}, err
	}
	_, err = q.DeleteReservation(ctx, token)
	return p, err
}

// DeleteProject deletes a project and queues the cleanup of its name, its reservation and its
// custom domains.
func DeleteProject(ctx context.Context, q *db.Queries, projectID, now int64) error {
	r, err := q.GetReservationByProject(ctx, projectID)
	if err == nil {
		err = ReleaseReservation(ctx, q, r.Token, now)
	}
	if err != nil && !IsNotFound(err) {
		return err
	}
	ds, err := q.ListProjectDomains(ctx, projectID)
	if err != nil {
		return err
	}
	for _, d := range ds {
		if err := ReleaseDomain(ctx, q, d, now); err != nil {
			return err
		}
	}
	if err := q.QueueProjectCleanup(ctx, db.QueueProjectCleanupParams{Now: now, ProjectID: projectID}); err != nil {
		return err
	}
	return q.DeleteProject(ctx, projectID)
}

// ReleaseDomain deletes a custom domain claim, read in the same transaction, and queues the cleanup
// of its certificate.
func ReleaseDomain(ctx context.Context, q *db.Queries, d db.Domain, now int64) error {
	if err := q.QueueDomainCleanup(ctx, db.QueueDomainCleanupParams{Now: now, Challenge: d.Challenge}); err != nil {
		return err
	}
	return q.ReleaseDomain(ctx, d.ID)
}

// DetachDomain releases a claim that has been failing since cutoff or longer. It reports whether
// the claim was detached: it may have recovered or been released since the caller read it.
func DetachDomain(ctx context.Context, q *db.Queries, challenge string, cutoff, now int64) (bool, error) {
	d, err := q.GetDomainByChallenge(ctx, challenge)
	if IsNotFound(err) || err == nil && (d.FailingSince == nil || *d.FailingSince > cutoff) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, ReleaseDomain(ctx, q, d, now)
}

// AbandonReservations releases every reservation. Renames don't survive a restart, so the server
// calls it at startup, before it accepts deploys.
func (s *Store) AbandonReservations(ctx context.Context, now int64) (int64, error) {
	var n int64
	err := s.Tx(ctx, func(q *db.Queries) error {
		rs, err := q.ListReservations(ctx)
		if err != nil {
			return err
		}
		for _, r := range rs {
			if err := ReleaseReservation(ctx, q, r.Token, now); err != nil {
				return err
			}
		}
		n = int64(len(rs))
		return nil
	})
	return n, err
}
