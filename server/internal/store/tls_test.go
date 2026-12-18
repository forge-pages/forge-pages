package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// legacyDB creates a database in dir as the release before version left it.
func legacyDB(t *testing.T, dir string, version int, data string) {
	t.Helper()
	ctx := context.Background()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := legacy.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL DEFAULT (unixepoch()))`)
	all, err := embedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.version >= version {
			break
		}
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec(`INSERT INTO schema_migrations (version, name) VALUES (?, ?)`, m.version, m.name)
	}
	exec(data)
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

var repos atomic.Int64

// newProject creates a project for a repository of its own.
func newProject(t *testing.T, s *Store, name string) db.Project {
	t.Helper()
	return must(s.CreateProject(context.Background(), db.CreateProjectParams{
		Forge: "forge.example", ForgeRepoID: fmt.Sprint("repo-", repos.Add(1)), RepoPath: "acme/" + name, NamespaceID: "1", NamespacePath: "acme",
		Name: name, ProductionBranch: "main", CreatedAt: 1, UpdatedAt: 1,
	}))(t)
}

// inTx runs fn in a transaction that must succeed.
func inTx(t *testing.T, s *Store, fn func(q *db.Queries) error) {
	t.Helper()
	if err := s.Tx(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

// desired describes the desired certificates as "kind name".
func desired(t *testing.T, s *Store) []string {
	t.Helper()
	out := []string{}
	for _, c := range must(s.ListDesiredCertificates(context.Background()))(t) {
		out = append(out, c.Kind+" "+c.Name)
	}
	return out
}

// cleanups describes the cleanup queue as "kind name project-record wildcard-record certificate".
func cleanups(t *testing.T, s *Store) []string {
	t.Helper()
	out := []string{}
	for _, c := range must(s.ListCleanups(context.Background()))(t) {
		out = append(out, fmt.Sprintf("%s %s %d%d%d", c.Kind, c.Name, c.ProjectRecord, c.WildcardRecord, c.Certificate))
	}
	slices.Sort(out)
	return out
}

func wantStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

func TestManagedTLSMigratesExistingData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// The server knows the preview TTL, so it says which previews count as active: those since 100.
	const activeSince = 100
	legacyDB(t, dir, 7, `
		INSERT INTO projects (id, forge, forge_repo_id, repo_path, namespace_id, namespace_path, name, created_at, updated_at) VALUES
			(1, 'f', '1', 'a/live', '1', 'a', 'live', 1, 1),
			(2, 'f', '2', 'a/production', '1', 'a', 'production', 1, 1),
			(3, 'f', '3', 'a/expired', '1', 'a', 'expired', 1, 1),
			(4, 'f', '4', 'a/registered', '1', 'a', 'registered', 1, 1),
			(5, 'f', '5', 'a/failed', '1', 'a', 'failed', 1, 1);
		INSERT INTO deployments (id, project_id, environment, preview_number, status, created_at) VALUES
			(1, 1, 'production', NULL, 'active', 1), (2, 1, 'pr-7', 7, 'active', 1), (3, 2, 'production', NULL, 'active', 1), (4, 3, 'pr-1', 1, 'active', 1);
		UPDATE projects SET active_deployment_id = 1 WHERE id = 1;
		UPDATE projects SET active_deployment_id = 3 WHERE id = 2;
		INSERT INTO previews (project_id, number, active_deployment_id, created_at, updated_at) VALUES
			(1, 7, 2, 1, 100), (3, 1, 4, 1, 99), (5, 1, NULL, 1, 200);
		INSERT INTO domains (project_id, domain, verified, created_at, challenge, position) VALUES
			(2, 'ok.example', 1, 1, 'c1', 0), (2, 'new.example', 0, 1, 'c2', 1);
	`)

	s := open(t, dir)
	stable := map[string]bool{}
	for _, p := range must(s.ListProjects(ctx))(t) {
		if p.PreviewWildcard != 0 || p.NamesChecked != 0 || len(p.StableID) != 32 {
			t.Fatalf("migrated project: %+v", p)
		}
		stable[p.StableID] = true
	}
	if len(stable) != 5 {
		t.Fatalf("stable IDs are not unique: %v", stable)
	}
	if p := must(s.GetProjectByName(ctx, "live"))(t); p.ID != 1 || p.ActiveDeploymentID == nil || *p.ActiveDeploymentID != 1 {
		t.Fatalf("migration changed the project: %+v", p)
	}
	if d := must(s.GetVerifiedDomain(ctx, "ok.example"))(t); d.Challenge != "c1" || d.RetainedPrimary != 0 {
		t.Fatalf("migration changed the claim: %+v", d)
	}
	wantStrings(t, "before seeding", desired(t, s), "domain ok.example")

	if n := must(s.RequireActivePreviewWildcards(ctx, activeSince))(t); n != 1 {
		t.Fatalf("seeded %d projects", n)
	}
	want := []string{"domain ok.example", "preview live"}
	wantStrings(t, "after the upgrade", desired(t, s), want...)
	live := must(s.GetProjectByName(ctx, "live"))(t)

	// The preview goes away, then the server restarts twice, much later. The requirement stays.
	pv := must(s.GetPreview(ctx, db.GetPreviewParams{ProjectID: live.ID, Number: 7}))(t)
	if err := s.DeletePreview(ctx, pv.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_ = s.Close()
		s = open(t, dir)
		if n := must(s.RequireActivePreviewWildcards(ctx, 10*activeSince))(t); n != 0 {
			t.Fatalf("a restart seeded %d projects", n)
		}
		wantStrings(t, "after a restart", desired(t, s), want...)
		if p := must(s.GetProjectByStableID(ctx, live.StableID))(t); p != live && (p.ID != live.ID || p.PreviewWildcard != 1) {
			t.Fatalf("restart changed the project: %+v", p)
		}
	}
	wantStrings(t, "cleanups", cleanups(t, s))
}

func TestPreviewWildcardRequirement(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	p := newProject(t, s, "docs")
	if p.StableID == "" || p.PreviewWildcard != 0 || p.NamesChecked != 0 {
		t.Fatalf("new project: %+v", p)
	}
	wantStrings(t, "registered without deployments", desired(t, s))

	// The first preview fails: there is never a preview row, but the requirement was committed.
	if p = must(s.RequirePreviewWildcard(ctx, p.StableID))(t); p.PreviewWildcard != 1 {
		t.Fatalf("requirement not set: %+v", p)
	}
	for range 2 {
		_ = s.Close()
		s = open(t, dir)
		must(s.RequireActivePreviewWildcards(ctx, 0))(t)
		wantStrings(t, "after a restart", desired(t, s), "preview docs")
	}
	if _, err := s.RequirePreviewWildcard(ctx, "deleted"); !IsNotFound(err) {
		t.Fatalf("unknown project: %v", err)
	}
}

func TestStableIDsOutliveDeletion(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	old := newProject(t, s, "docs")
	inTx(t, s, func(q *db.Queries) error { return DeleteProject(ctx, q, old.ID, 10) })
	again := newProject(t, s, "docs")
	if again.ID != old.ID {
		t.Skip("SQLite no longer reuses the row ID")
	}
	if again.StableID == old.StableID {
		t.Fatal("the recreated project has the old stable ID")
	}
	// Work for the deleted project can't touch the new one.
	if n := must(s.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: old.StableID, Name: "docs"}))(t); n != 0 {
		t.Fatal("a stale check marked the recreated project")
	}
	if _, err := s.RequirePreviewWildcard(ctx, old.StableID); !IsNotFound(err) {
		t.Fatalf("a stale preview changed the recreated project: %v", err)
	}
}

func TestNamesCheckedFollowsTheName(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	p := newProject(t, s, "docs")
	check := func(name string) int64 {
		return must(s.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: name}))(t)
	}
	if check("other") != 0 || check("docs") != 1 {
		t.Fatal("only the current name can be marked")
	}
	if err := s.SetProjectName(ctx, db.SetProjectNameParams{Name: "handbook", UpdatedAt: 2, ID: p.ID}); err != nil {
		t.Fatal(err)
	}
	if p := must(s.GetProject(ctx, p.ID))(t); p.Name != "handbook" || p.NamesChecked != 0 {
		t.Fatalf("an unchecked name counts as checked: %+v", p)
	}
}

func TestRename(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	p := newProject(t, s, "docs")
	must(s.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: p.StableID, Name: "docs"}))(t)
	var r db.NameReservation
	inTx(t, s, func(q *db.Queries) (err error) {
		r, err = ReserveName(ctx, q, p.ID, "handbook", 5)
		return err
	})
	if r.Name != "handbook" || r.ProjectID != p.ID || len(r.Token) != 32 || r.CreatedAt != 5 {
		t.Fatalf("reservation: %+v", r)
	}
	wantStrings(t, "production only", desired(t, s))

	// A first preview arrives while the rename is prepared: both names need a wildcard now.
	must(s.RequirePreviewWildcard(ctx, p.StableID))(t)
	wantStrings(t, "both names", desired(t, s), "candidate handbook", "preview docs")
	if n := must(s.MarkReservationChecked(ctx, r.Token))(t); n != 1 {
		t.Fatal("reservation not marked as checked")
	}

	var renamed db.Project
	inTx(t, s, func(q *db.Queries) (err error) {
		renamed, err = CommitRename(ctx, q, r.Token, 9)
		return err
	})
	if renamed.ID != p.ID || renamed.StableID != p.StableID || renamed.Name != "handbook" || renamed.NamesChecked != 1 || renamed.PreviewWildcard != 1 || renamed.UpdatedAt != 9 {
		t.Fatalf("renamed project: %+v", renamed)
	}
	wantStrings(t, "after the rename", desired(t, s), "preview handbook")
	wantStrings(t, "cleanup of the old name", cleanups(t, s), "project docs 111")
	if rs := must(s.ListReservations(ctx))(t); len(rs) != 0 {
		t.Fatalf("reservation left: %+v", rs)
	}
	newProject(t, s, "docs") // the old name is free at once

	err := s.Tx(ctx, func(q *db.Queries) error {
		_, err := CommitRename(ctx, q, r.Token, 10)
		return err
	})
	if !IsNotFound(err) {
		t.Fatalf("a late rename committed: %v", err)
	}
}

func TestFailedRenameCleansUpWhatItCreated(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	p := newProject(t, s, "docs")
	reserve := func(name string) (r db.NameReservation) {
		t.Helper()
		inTx(t, s, func(q *db.Queries) (err error) {
			r, err = ReserveName(ctx, q, p.ID, name, 5)
			return err
		})
		return r
	}
	release := func(r db.NameReservation) {
		t.Helper()
		inTx(t, s, func(q *db.Queries) error { return ReleaseReservation(ctx, q, r.Token, 6) })
	}
	mark := func(r db.NameReservation, project, wildcard, certificate int64) int64 {
		return must(s.MarkReservationResources(ctx, db.MarkReservationResourcesParams{
			ProjectRecord: project, WildcardRecord: wildcard, Certificate: certificate, Token: r.Token,
		}))(t)
	}

	release(reserve("untouched"))
	wantStrings(t, "nothing created", cleanups(t, s))

	// The project record existed before the attempt, so only the wildcard record is listed.
	r := reserve("handbook")
	mark(r, 0, 1, 0)
	mark(r, 0, 0, 0) // marks accumulate

	// A newer deploy takes the rename over, and with it the cleanup. The old attempt can't end it.
	newer := reserve("handbook")
	if newer.Token == r.Token || newer.WildcardRecord != 1 {
		t.Fatalf("taken over: %+v", newer)
	}
	release(r)
	if n := mark(r, 1, 1, 1); n != 0 {
		t.Fatal("a superseded attempt still holds the reservation")
	}
	wantStrings(t, "superseded attempt", cleanups(t, s))
	mark(newer, 0, 0, 1)

	// Another name replaces the reservation.
	other := reserve("manual")
	wantStrings(t, "replaced reservation", cleanups(t, s), "project handbook 011")
	mark(other, 1, 0, 0)
	if p := must(s.GetProject(ctx, p.ID))(t); p.Name != "docs" {
		t.Fatalf("the project lost its name: %+v", p)
	}

	// Renames don't survive a restart.
	if n := must(s.AbandonReservations(ctx, 7))(t); n != 1 {
		t.Fatalf("abandoned %d reservations", n)
	}
	if n := must(s.AbandonReservations(ctx, 8))(t); n != 0 {
		t.Fatalf("abandoned %d reservations again", n)
	}
	wantStrings(t, "abandoned", cleanups(t, s), "project handbook 011", "project manual 100")
}

func TestReservedNamesAreExclusive(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	docs, blog := newProject(t, s, "docs"), newProject(t, s, "blog")
	reserve := func(p db.Project, name string) error {
		return s.Tx(ctx, func(q *db.Queries) error {
			_, err := ReserveName(ctx, q, p.ID, name, 1)
			return err
		})
	}
	if err := reserve(docs, "handbook"); err != nil {
		t.Fatal(err)
	}
	_, create := s.CreateProject(ctx, db.CreateProjectParams{Forge: "f", ForgeRepoID: "9", RepoPath: "a/b", NamespaceID: "1", NamespacePath: "a", Name: "handbook", ProductionBranch: "main"})
	for what, err := range map[string]error{
		"registering a reserved name":       create,
		"renaming to a reserved name":       s.SetProjectName(ctx, db.SetProjectNameParams{Name: "handbook", ID: blog.ID}),
		"reserving a reserved name":         reserve(blog, "handbook"),
		"reserving another project's name":  reserve(docs, "blog"),
		"reserving the project's own name":  reserve(docs, "docs"),
		"renaming to another project's one": s.SetProjectName(ctx, db.SetProjectNameParams{Name: "docs", ID: blog.ID}),
	} {
		if !IsUniqueViolation(err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// The failed attempts rolled back, so the first reservation is still there.
	if r := must(s.GetReservationByName(ctx, "handbook"))(t); r.ProjectID != docs.ID {
		t.Fatalf("reservation: %+v", r)
	}
	// Changes that keep the name are fine.
	if err := s.SetProjectName(ctx, db.SetProjectNameParams{Name: "docs", ID: docs.ID}); err != nil {
		t.Fatal(err)
	}
}

func claim(t *testing.T, s *Store, p db.Project, domain string, position int64, verified bool) db.Domain {
	t.Helper()
	ctx := context.Background()
	d := must(s.ClaimDomain(ctx, db.ClaimDomainParams{ProjectID: p.ID, Domain: domain, Position: position, CreatedAt: 1, Challenge: p.Name + "/" + domain}))(t)
	if verified {
		d = must(s.MarkDomainOK(ctx, db.MarkDomainOKParams{VerifiedAt: Ptr(int64(1)), LastCheckedAt: Ptr(int64(1)), Challenge: d.Challenge}))(t)
	}
	return d
}

func TestDeleteProjectQueuesCleanup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	checked, unchecked := newProject(t, s, "docs"), newProject(t, s, "legacy")
	must(s.MarkProjectNamesChecked(ctx, db.MarkProjectNamesCheckedParams{StableID: checked.StableID, Name: "docs"}))(t)
	claim(t, s, checked, "docs.example", 0, true)
	claim(t, s, checked, "unverified.example", 1, false)
	inTx(t, s, func(q *db.Queries) error {
		r, err := ReserveName(ctx, q, checked.ID, "handbook", 1)
		if err != nil {
			return err
		}
		_, err = q.MarkReservationResources(ctx, db.MarkReservationResourcesParams{ProjectRecord: 1, Token: r.Token})
		return err
	})
	// A plain delete must not lose the reservation's cleanup.
	if err := s.DeleteProject(ctx, checked.ID); err == nil {
		t.Fatal("deleted a project with a reservation")
	}
	inTx(t, s, func(q *db.Queries) error {
		if err := DeleteProject(ctx, q, checked.ID, 10); err != nil {
			return err
		}
		return DeleteProject(ctx, q, unchecked.ID, 10)
	})

	// The queue outlives the rows and a restart. The server never touched the DNS of the unchecked
	// project, so there is nothing to remove but a certificate.
	_ = s.Close()
	s = open(t, dir)
	want := []string{"domain docs.example 001", "project docs 111", "project handbook 100", "project legacy 001"}
	wantStrings(t, "cleanups", cleanups(t, s), want...)
	wantStrings(t, "desired", desired(t, s))

	if due := must(s.ListDueCleanups(ctx, 9))(t); len(due) != 0 {
		t.Fatalf("due early: %+v", due)
	}
	due := must(s.ListDueCleanups(ctx, 10))(t)
	if len(due) != 4 {
		t.Fatalf("due: %+v", due)
	}
	if err := s.RetryCleanup(ctx, db.RetryCleanupParams{LastError: "provider down", NextAttemptAt: 60, ID: due[0].ID}); err != nil {
		t.Fatal(err)
	}
	for _, c := range due[1:] {
		if err := s.CompleteCleanup(ctx, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if due := must(s.ListDueCleanups(ctx, 59))(t); len(due) != 0 {
		t.Fatalf("due before the next attempt: %+v", due)
	}
	left := must(s.ListDueCleanups(ctx, 60))(t)
	if len(left) != 1 || left[0].ID != due[0].ID || left[0].Attempts != 1 || left[0].LastError != "provider down" {
		t.Fatalf("after a failure: %+v", left)
	}

	// Finishing an old job never removes a newer one: IDs aren't reused.
	if err := s.CompleteCleanup(ctx, left[0].ID); err != nil {
		t.Fatal(err)
	}
	again := newProject(t, s, "docs")
	inTx(t, s, func(q *db.Queries) error { return DeleteProject(ctx, q, again.ID, 70) })
	for _, c := range must(s.ListCleanups(ctx))(t) {
		for _, old := range due {
			if c.ID == old.ID {
				t.Fatalf("cleanup ID %d was reused", c.ID)
			}
		}
		if c.Owner != again.StableID {
			t.Fatalf("owner %q, want %q", c.Owner, again.StableID)
		}
	}
}

func TestDetachDomain(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	d := claim(t, s, newProject(t, s, "docs"), "docs.example", 0, true)
	detach := func(cutoff int64) (ok bool) {
		t.Helper()
		inTx(t, s, func(q *db.Queries) (err error) {
			ok, err = DetachDomain(ctx, q, d.Challenge, cutoff, 100)
			return err
		})
		return ok
	}
	if detach(100) {
		t.Fatal("detached a healthy domain")
	}
	must(s.MarkDomainFailing(ctx, db.MarkDomainFailingParams{LastCheckedAt: Ptr(int64(50)), FailingSince: Ptr(int64(50)), Challenge: d.Challenge}))(t)
	wantStrings(t, "in the grace period", desired(t, s), "domain docs.example")
	if detach(49) || !detach(50) || detach(50) {
		t.Fatal("a domain is detached once it fails for long enough, and only once")
	}
	wantStrings(t, "desired", desired(t, s))
	wantStrings(t, "cleanups", cleanups(t, s), "domain docs.example 001")
}

func TestRetainedPrimary(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	p, other := newProject(t, s, "docs"), newProject(t, s, "blog")
	next, old := claim(t, s, p, "new.example", 0, false), claim(t, s, p, "old.example", 1, true)
	alias := claim(t, s, p, "alias.example", 2, true)
	claim(t, s, other, "blog.example", 0, true)
	candidates := func() (out []string) {
		t.Helper()
		for _, d := range must(s.ListPrimaryCandidates(ctx, p.ID))(t) {
			out = append(out, d.Domain)
		}
		return out
	}
	retain := func(challenge string) {
		t.Helper()
		if err := s.RetainPrimary(ctx, db.RetainPrimaryParams{Challenge: challenge, ProjectID: p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(challenge string) {
		t.Helper()
		if err := s.FinishPrimaryTransition(ctx, challenge); err != nil {
			t.Fatal(err)
		}
	}
	wantStrings(t, "aliases are never promoted", candidates())
	retain(alias.Challenge)
	retain(old.Challenge) // only one at a time
	for range 2 {
		_ = s.Close()
		s = open(t, dir)
		wantStrings(t, "after a restart", candidates(), "old.example")
	}

	finish(next.Challenge) // not verified
	finish(old.Challenge)  // not the configured primary
	finish("blog/blog.example")
	wantStrings(t, "still changing", candidates(), "old.example")
	must(s.MarkDomainOK(ctx, db.MarkDomainOKParams{Challenge: next.Challenge}))(t)
	wantStrings(t, "configured first", candidates(), "new.example", "old.example")
	finish(next.Challenge)
	wantStrings(t, "finished", candidates(), "new.example")

	// Releasing the claim drops the marker, also when the domain is claimed again.
	retain(old.Challenge)
	inTx(t, s, func(q *db.Queries) error { return ReleaseDomain(ctx, q, old, 5) })
	claim(t, s, p, "old.example", 1, true)
	wantStrings(t, "released", candidates(), "new.example")
}
