package deploy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// fakeTLS covers names when a test says so.
type fakeTLS struct {
	mu       sync.Mutex
	ready    map[coverage]bool
	fail     map[coverage]error
	conflict map[string]error
	onCheck  func(label string)
	checks   []string
	waits    []coverage // every wait that wasn't ready, i.e. needs an order
	changed  int
}

func (f *fakeTLS) CheckProject(_ context.Context, label string) error {
	f.mu.Lock()
	f.checks = append(f.checks, label)
	err, hook := f.conflict[label], f.onCheck
	f.mu.Unlock()
	if hook != nil {
		hook(label)
	}
	return err
}

func (f *fakeTLS) ProjectReady(_ context.Context, label string, preview bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready[coverage{label, preview}]
}

func (f *fakeTLS) WaitProject(ctx context.Context, label string, preview bool, progress func(stage, message string)) error {
	c := coverage{label, preview}
	progress(apitypes.DeployStageCertificate, "waiting for "+label)
	f.mu.Lock()
	f.waits = append(f.waits, c)
	f.mu.Unlock()
	for {
		f.mu.Lock()
		ready, err := f.ready[c], f.fail[c]
		f.mu.Unlock()
		if ready || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *fakeTLS) Changed() {
	f.mu.Lock()
	f.changed++
	f.mu.Unlock()
}

func (f *fakeTLS) setReady(label string, preview bool) {
	f.mu.Lock()
	f.ready[coverage{label, preview}] = true
	f.mu.Unlock()
}

func (f *fakeTLS) waiting(label string, preview bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.waits, coverage{label, preview})
}

func (f *fakeTLS) orders() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waits)
}

type fakeNamespaces struct{ disabled atomic.Bool }

func (n *fakeNamespaces) Allowed(context.Context, string, string, string) (bool, error) {
	return !n.disabled.Load(), nil
}

type noDomains struct{}

func (noDomains) Apply(context.Context, db.Project, []string, func()) ([]string, error) {
	return nil, nil
}
func (noDomains) Primary(context.Context, []db.Domain) (d db.Domain, ok bool) { return d, false }
func (noDomains) ActivePrimary(context.Context, int64) (d db.Domain, ok bool, err error) {
	return d, false, nil
}

type fixture struct {
	*Service
	t   *testing.T
	tls *fakeTLS
	ns  *fakeNamespaces
}

// newFixture has a ready base wildcard and nothing else.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sites := sitestore.New(dir)
	if err := sites.Init(); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ns: &fakeNamespaces{}, tls: &fakeTLS{
		ready: map[coverage]bool{{"docs", false}: true, {"handbook", false}: true}, fail: map[coverage]error{}, conflict: map[string]error{},
	}}
	cfg := &config.Server{BaseDomain: "pages.example.com"}
	cfg.Production.KeepDeployments = 3
	f.Service = &Service{
		Store: st, Sites: sites, Cfg: cfg, Namespaces: f.ns, Domains: noDomains{}, TLS: f.tls,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now,
	}
	return f
}

func ci(pr int) Caller {
	id := &oidc.Identity{Forge: "forge.example", RepoID: "1", RepoPath: "acme/docs", NamespaceID: "7", NamespacePath: "acme", Ref: "refs/heads/main"}
	if pr > 0 {
		id.Ref, id.PRNumber, id.PullRequest = "refs/pull/1/merge", pr, true
	}
	return Caller{CI: id}
}

type outcome struct {
	res    *apitypes.DeployResult
	err    error
	stages []string
}

// start runs a deploy of one page in the background.
func (f *fixture) start(ctx context.Context, c Caller, name, body string) <-chan outcome {
	out := make(chan outcome, 1)
	upload := archive(f.t, entry{name: "index.html", body: body})
	go func() {
		var o outcome
		o.res, o.err = f.Deploy(ctx, c, apitypes.DeployRequest{Config: repoconfig.Repo{Name: name}}, bytes.NewReader(upload),
			func(p apitypes.DeployProgress) { o.stages = append(o.stages, p.Stage) })
		out <- o
	}()
	return out
}

func (f *fixture) deploy(c Caller, name, body string) *apitypes.DeployResult {
	f.t.Helper()
	o := <-f.start(context.Background(), c, name, body)
	if o.err != nil {
		f.t.Fatal(o.err)
	}
	return o.res
}

func (f *fixture) waitForWait(label string, preview bool) {
	f.t.Helper()
	waitFor(f.t, func() bool { return f.tls.waiting(label, preview) })
}

func (f *fixture) project() db.Project {
	f.t.Helper()
	p, err := f.Store.GetProjectByRepo(context.Background(), db.GetProjectByRepoParams{Forge: "forge.example", ForgeRepoID: "1"})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// serves checks what production (pr 0) or a preview publishes; "" means nothing.
func (f *fixture) serves(name string, pr int, want string) {
	f.t.Helper()
	var id int64
	var err error
	if pr == 0 {
		var r db.ResolveProductionByNameRow
		r, err = f.Store.ResolveProductionByName(context.Background(), name)
		id = r.DeploymentID
	} else {
		var r db.ResolvePreviewByNameRow
		r, err = f.Store.ResolvePreviewByName(context.Background(), db.ResolvePreviewByNameParams{Name: name, Number: int64(pr)})
		id = r.DeploymentID
	}
	if want == "" {
		if !store.IsNotFound(err) {
			f.t.Fatalf("%s #%d publishes deployment %d: %v", name, pr, id, err)
		}
		return
	}
	if err != nil {
		f.t.Fatalf("%s #%d: %v", name, pr, err)
	}
	got, err := os.ReadFile(filepath.Join(f.Sites.Dir(id), "index.html"))
	if err != nil || string(got) != want {
		f.t.Fatalf("%s #%d serves %q, want %q (%v)", name, pr, got, want, err)
	}
}

func (f *fixture) noStaging() {
	f.t.Helper()
	entries, err := os.ReadDir(f.Sites.StagingDir())
	if err != nil || len(entries) != 0 {
		f.t.Fatalf("staging left over: %v %v", entries, err)
	}
}

func wantCode(t *testing.T, err error, code string) apierr.Error {
	t.Helper()
	e, ok := apierr.As(err)
	if !ok || e.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
	return *e
}

func TestFirstPreviewWaitsForItsWildcard(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.start(ctx, ci(1), "", "one")
	f.waitForWait("docs", true)

	// The registration is committed, nothing is published and nobody is blocked.
	p := f.project()
	if p.Name != "docs" || p.PreviewWildcard != 1 || p.NamesChecked != 1 {
		t.Fatalf("registered %+v", p)
	}
	f.serves("docs", 1, "")
	if _, err := f.Store.RequirePreviewWildcard(ctx, p.StableID); err != nil {
		t.Fatalf("write during the wait: %v", err)
	}
	f.deploy(ci(0), "", "production")
	f.serves("docs", 0, "production")

	f.tls.setReady("docs", true)
	o := <-first
	if o.err != nil {
		t.Fatal(o.err)
	}
	if want := []string{apitypes.DeployStageCertificate, apitypes.DeployStageActivating}; !slices.Equal(o.stages, want) {
		t.Fatalf("stages %v", o.stages)
	}
	f.serves("docs", 1, "one")

	// Later previews reuse the wildcard, without progress, orders or another DNS check.
	o = <-f.start(ctx, ci(2), "", "two")
	if o.err != nil || len(o.stages) != 0 || f.tls.orders() != 1 || len(f.tls.checks) != 1 {
		t.Fatalf("%v, stages %v, orders %d, checks %v", o.err, o.stages, f.tls.orders(), f.tls.checks)
	}
	f.serves("docs", 2, "two")
	f.noStaging()
}

func TestNewerDeployWinsDuringTheWait(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.start(ctx, ci(1), "", "A")
	f.waitForWait("docs", true)

	b := f.start(ctx, ci(1), "", "B")
	wantCode(t, (<-a).err, "superseded")
	f.tls.setReady("docs", true)
	if o := <-b; o.err != nil {
		t.Fatal(o.err)
	}
	f.serves("docs", 1, "B")
	f.noStaging()
}

// A waits for TLS, B starts uploading, A's certificate is ready and A queues again, B publishes.
func TestNewerUploadBeatsARequeuedDeploy(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.start(ctx, ci(1), "", "A")
	f.waitForWait("docs", true)

	upload := archive(t, entry{name: "index.html", body: "B"})
	body, w := io.Pipe()
	b := make(chan error, 1)
	go func() {
		_, err := f.Deploy(ctx, ci(1), apitypes.DeployRequest{}, body, nil)
		b <- err
	}()
	if _, err := w.Write(upload[:10]); err != nil { // B holds the lock once this was read
		t.Fatal(err)
	}
	f.tls.setReady("docs", true)
	key := repoKey{"forge.example", "1"}
	waitFor(t, func() bool {
		f.locks.mu.Lock()
		defer f.locks.mu.Unlock()
		return len(f.locks.m[key].waiting) == 1
	})
	if _, err := w.Write(upload[10:]); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	wantCode(t, (<-a).err, "superseded")
	if err := <-b; err != nil {
		t.Fatal(err)
	}
	f.serves("docs", 1, "B")
	f.noStaging()
}

// The wait can end at the moment a newer deploy publishes: A passes it, then finds B was activated.
func TestStaleDeployCannotActivateAfterItsWait(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.start(ctx, ci(1), "", "A")
	f.waitForWait("docs", true)
	p := f.project()

	// Hold the lock so that A finishes its wait and queues again.
	release, err := f.locks.acquire(ctx, repoKey{p.Forge, p.ForgeRepoID}, operation{})
	if err != nil {
		t.Fatal(err)
	}
	f.tls.setReady("docs", true)
	waitFor(t, func() bool {
		f.locks.mu.Lock()
		defer f.locks.mu.Unlock()
		return len(f.locks.m[repoKey{p.Forge, p.ForgeRepoID}].waiting) == 1
	})
	f.generations.invalidate(repoKey{p.Forge, p.ForgeRepoID}, "pr-1")
	release()
	wantCode(t, (<-a).err, "superseded")
	f.serves("docs", 1, "")
	f.noStaging()
}

func TestOperationsSupersedeWaitingDeploys(t *testing.T) {
	ctx := context.Background()
	t.Run("preview deletion", func(t *testing.T) {
		f := newFixture(t)
		one := f.start(ctx, ci(1), "", "one")
		f.waitForWait("docs", true)
		two := f.start(ctx, ci(2), "", "two")
		waitFor(t, func() bool { return f.tls.orders() == 2 })
		// PR 1 was closed before its first deploy was published.
		if existed, err := f.DeletePreview(ctx, f.project(), 1); err != nil || existed {
			t.Fatalf("existed %v, %v", existed, err)
		}
		wantCode(t, (<-one).err, "superseded")
		f.tls.setReady("docs", true)
		if o := <-two; o.err != nil {
			t.Fatal(o.err)
		}
		f.serves("docs", 1, "")
		f.serves("docs", 2, "two")
		if f.project().PreviewWildcard != 1 {
			t.Fatal("deleting a preview dropped the wildcard")
		}
	})
	t.Run("rollback", func(t *testing.T) {
		f := newFixture(t)
		f.deploy(ci(0), "", "v1")
		f.deploy(ci(0), "", "v2")
		f.tls.mu.Lock()
		f.tls.ready[coverage{"docs", false}] = false
		f.tls.mu.Unlock()
		v3 := f.start(ctx, ci(0), "", "v3")
		f.waitForWait("docs", false)
		if _, err := f.Rollback(ctx, f.project(), 0); err != nil {
			t.Fatal(err)
		}
		wantCode(t, (<-v3).err, "superseded")
		f.tls.setReady("docs", false)
		f.serves("docs", 0, "v1")
	})
	t.Run("project deletion and recreation", func(t *testing.T) {
		f := newFixture(t)
		old := f.start(ctx, ci(1), "", "old")
		f.waitForWait("docs", true)
		p := f.project()
		if err := f.DeleteProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		wantCode(t, (<-old).err, "superseded")
		jobs, err := f.Store.ListCleanups(ctx)
		if err != nil || len(jobs) != 1 || jobs[0].Name != "docs" || jobs[0].Owner != p.StableID {
			t.Fatalf("cleanups %+v, %v", jobs, err)
		}
		f.tls.setReady("docs", true)
		f.deploy(ci(1), "", "new")
		f.serves("docs", 1, "new")
		// Retrying the first deletion must not touch the recreated project.
		if err := f.DeleteProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		if _, err := f.DeletePreview(ctx, p, 1); err != nil {
			t.Fatal(err)
		}
		f.serves("docs", 1, "new")
	})
}

func TestProvisioningTimeout(t *testing.T) {
	f := newFixture(t)
	f.ProvisionTimeout = 20 * time.Millisecond
	ctx := context.Background()
	e := wantCode(t, (<-f.start(ctx, ci(1), "", "failed")).err, "tls_timeout")
	if e.Status != 504 || e.Hint == "" {
		t.Fatalf("%+v", e)
	}
	f.noStaging()
	// The certificate arrives late. Only another deploy publishes.
	f.tls.setReady("docs", true)
	time.Sleep(10 * time.Millisecond)
	f.serves("docs", 1, "")
	f.deploy(ci(1), "", "retried")
	f.serves("docs", 1, "retried")
}

func TestProvisioningErrorKeepsThePreviousDeployment(t *testing.T) {
	f := newFixture(t)
	f.deploy(ci(0), "", "v1")
	f.tls.ready[coverage{"docs", false}] = false
	f.tls.fail[coverage{"docs", false}] = apierr.BadGateway("tls_unavailable", "next attempt in 3h")
	wantCode(t, (<-f.start(context.Background(), ci(0), "", "v2")).err, "tls_unavailable")
	f.serves("docs", 0, "v1")
	f.tls.fail[coverage{"docs", false}] = errors.New("secret detail")
	if e := wantCode(t, (<-f.start(context.Background(), ci(0), "", "v2")).err, "tls_unavailable"); bytes.Contains([]byte(e.Message), []byte("secret")) {
		t.Fatalf("leaks an internal error: %s", e.Message)
	}
}

func TestClientGoneDuringTheWait(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	o := f.start(ctx, ci(1), "", "gone")
	f.waitForWait("docs", true)
	cancel()
	if err := (<-o).err; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	f.tls.setReady("docs", true)
	f.serves("docs", 1, "")
	f.noStaging()
	if len(f.locks.m) != 0 || len(f.generations.m) != 0 {
		t.Fatalf("left over: %v %v", f.locks.m, f.generations.m)
	}
}

func TestAuthorizationIsRepeatedAfterTheWait(t *testing.T) {
	ctx := context.Background()
	t.Run("namespace disabled", func(t *testing.T) {
		f := newFixture(t)
		o := f.start(ctx, ci(1), "", "x")
		f.waitForWait("docs", true)
		f.ns.disabled.Store(true)
		f.tls.setReady("docs", true)
		wantCode(t, (<-o).err, "namespace_not_enabled")
		f.serves("docs", 1, "")
	})
	t.Run("production branch changed", func(t *testing.T) {
		f := newFixture(t)
		f.tls.ready[coverage{"docs", false}] = false
		o := f.start(ctx, ci(0), "", "x")
		f.waitForWait("docs", false)
		if err := f.Store.SetProductionBranch(ctx, db.SetProductionBranchParams{ProductionBranch: "release", ID: f.project().ID}); err != nil {
			t.Fatal(err)
		}
		f.tls.setReady("docs", false)
		wantCode(t, (<-o).err, "not_production_branch")
		f.serves("docs", 0, "")
	})
	t.Run("token revoked", func(t *testing.T) {
		f := newFixture(t)
		acc, err := f.Store.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: "admin"})
		if err != nil {
			t.Fatal(err)
		}
		tok, err := f.Store.CreateDeployToken(ctx, db.CreateDeployTokenParams{
			TokenHash: "h", Forge: "forge.example", ForgeRepoID: "1", RepoPath: "acme/docs", NamespaceID: "7", NamespacePath: "acme",
			Scopes: "preview:deploy production:deploy", CreatedBy: acc.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		f.tls.ready[coverage{"docs", false}] = false
		o := f.start(ctx, Caller{Token: &tok}, "", "x")
		f.waitForWait("docs", false)
		if err := f.Store.DeleteDeployToken(ctx, tok.ID); err != nil {
			t.Fatal(err)
		}
		f.tls.setReady("docs", false)
		wantCode(t, (<-o).err, "invalid_token")
		f.serves("docs", 0, "")
	})
}

func (f *fixture) otherProject(name string) {
	_, err := f.Store.CreateProject(context.Background(), db.CreateProjectParams{
		Forge: "forge.example", ForgeRepoID: "other-" + name, RepoPath: "other/" + name, NamespaceID: "8", NamespacePath: "other",
		Name: name, ProductionBranch: "main",
	})
	if err != nil {
		f.t.Error(err)
	}
}

func TestRegistrationChecksDNS(t *testing.T) {
	ctx := context.Background()
	t.Run("conflict", func(t *testing.T) {
		f := newFixture(t)
		f.tls.conflict["docs"] = apierr.Conflict("dns_conflict", "docs has an MX record")
		wantCode(t, (<-f.start(ctx, ci(0), "", "x")).err, "dns_conflict")
		if n, err := f.Store.ProjectNameExists(ctx, "docs"); err != nil || n != 0 {
			t.Fatalf("a conflicting name was bound: %d %v", n, err)
		}
		// The repo config can pick another name.
		if res := f.deploy(ci(0), "handbook", "x"); res.Project != "handbook" {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("name taken during the check", func(t *testing.T) {
		f := newFixture(t)
		f.tls.setReady("docs-acme", false)
		f.tls.onCheck = func(label string) {
			if label == "docs" {
				f.otherProject("docs")
			}
		}
		res := f.deploy(ci(0), "", "x")
		if res.Project != "docs-acme" || !slices.Equal(f.tls.checks, []string{"docs", "docs-acme"}) {
			t.Fatalf("%+v, checks %v", res, f.tls.checks)
		}
	})
	t.Run("invalid upload registers nothing", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Deploy(ctx, ci(1), apitypes.DeployRequest{}, bytes.NewReader([]byte("not an archive")), nil)
		wantCode(t, err, "invalid_archive")
		if len(f.tls.checks) != 0 {
			t.Fatalf("checked %v", f.tls.checks)
		}
	})
}

// withPreview publishes production and preview 1 of docs.
func withPreview(t *testing.T) *fixture {
	f := newFixture(t)
	f.tls.setReady("docs", true)
	f.deploy(ci(0), "", "v1")
	f.deploy(ci(1), "", "preview")
	return f
}

func (f *fixture) reservations(want int) {
	f.t.Helper()
	rs, err := f.Store.ListReservations(context.Background())
	if err != nil || len(rs) != want {
		f.t.Fatalf("want %d reservations, got %+v (%v)", want, rs, err)
	}
}

func TestRenameWaitsForTheNewWildcard(t *testing.T) {
	f := withPreview(t)
	ctx := context.Background()
	oldID := f.project().StableID
	o := f.start(ctx, ci(0), "handbook", "v2")
	f.waitForWait("handbook", true)

	// The old hosts keep serving and the new name is reserved.
	f.serves("docs", 0, "v1")
	f.serves("docs", 1, "preview")
	f.serves("handbook", 0, "")
	f.reservations(1)
	other := ci(0)
	other.CI = &oidc.Identity{Forge: "forge.example", RepoID: "2", RepoPath: "acme/x", NamespaceID: "7", NamespacePath: "acme", Ref: "refs/heads/main"}
	wantCode(t, (<-f.start(ctx, other, "handbook", "x")).err, "name_taken")

	f.tls.setReady("handbook", true)
	res := <-o
	if res.err != nil {
		t.Fatal(res.err)
	}
	if len(res.res.Warnings) != 1 {
		t.Fatalf("warnings %q", res.res.Warnings)
	}
	f.serves("handbook", 0, "v2")
	f.serves("handbook", 1, "preview")
	f.serves("docs", 0, "")
	f.reservations(0)
	if p := f.project(); p.NamesChecked != 1 || p.PreviewWildcard != 1 {
		t.Fatalf("%+v", p)
	}
	jobs, err := f.Store.ListCleanups(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "docs" || jobs[0].Owner != oldID {
		t.Fatalf("cleanups %+v, %v", jobs, err)
	}
}

func TestFailedRenameKeepsTheOldName(t *testing.T) {
	f := withPreview(t)
	ctx := context.Background()
	candidate := coverage{"handbook", true}
	o := f.start(ctx, ci(0), "handbook", "v2")
	f.waitForWait("handbook", true)
	// What the certificate service does before it creates anything.
	r, err := f.Store.GetReservationByName(ctx, "handbook")
	if err != nil || r.NamesChecked != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := f.Store.MarkReservationResources(ctx, db.MarkReservationResourcesParams{ProjectRecord: 1, WildcardRecord: 1, Certificate: 1, Token: r.Token}); err != nil {
		t.Fatal(err)
	}
	f.tls.mu.Lock()
	f.tls.fail[candidate] = apierr.BadGateway("tls_unavailable", "the CA is down")
	f.tls.mu.Unlock()
	wantCode(t, (<-o).err, "tls_unavailable")
	f.reservations(0)
	jobs, err := f.Store.ListCleanups(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "handbook" || jobs[0].Owner != r.Token {
		t.Fatalf("cleanups %+v, %v", jobs, err)
	}
	// A late certificate doesn't switch names, a retry does.
	f.tls.mu.Lock()
	delete(f.tls.fail, candidate)
	f.tls.ready[candidate] = true
	f.tls.mu.Unlock()
	f.serves("docs", 0, "v1")
	f.serves("docs", 1, "preview")
	f.deploy(ci(0), "handbook", "v3")
	f.serves("handbook", 0, "v3")
}

func TestRenameConflicts(t *testing.T) {
	f := withPreview(t)
	ctx := context.Background()
	f.tls.conflict["handbook"] = apierr.Conflict("dns_conflict", "handbook has an A record")
	wantCode(t, (<-f.start(ctx, ci(0), "handbook", "v2")).err, "dns_conflict")
	f.otherProject("taken")
	wantCode(t, (<-f.start(ctx, ci(0), "taken", "v2")).err, "name_taken")
	wantCode(t, (<-f.start(ctx, ci(0), "api", "v2")).err, "invalid_name")
	f.reservations(0)
	f.serves("docs", 0, "v1")
}

// A preview that arrives during a rename makes the new name's wildcard necessary too.
func TestFirstPreviewDuringRename(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.deploy(ci(0), "", "v1")
	f.tls.mu.Lock()
	f.tls.ready[coverage{"handbook", false}] = false
	f.tls.mu.Unlock()
	rename := f.start(ctx, ci(0), "handbook", "v2")
	f.waitForWait("handbook", false)
	preview := f.start(ctx, ci(1), "", "preview")
	f.waitForWait("docs", true)

	f.tls.setReady("handbook", false)
	f.waitForWait("handbook", true)
	f.serves("docs", 0, "v1")
	f.tls.setReady("handbook", true)
	if o := <-rename; o.err != nil {
		t.Fatal(o.err)
	}
	// The preview waited for the old name, which nobody needs any more. It follows the rename.
	f.tls.mu.Lock()
	f.tls.fail[coverage{"docs", true}] = apierr.Conflict("superseded", "*.docs is no longer needed")
	f.tls.mu.Unlock()
	o := <-preview
	if o.err != nil || o.res.Project != "handbook" {
		t.Fatalf("%+v %v", o.res, o.err)
	}
	f.serves("handbook", 1, "preview")
}

// A newer production deploy takes the reservation over. The older one must not release it.
func TestNewerDeployTakesOverRename(t *testing.T) {
	f := withPreview(t)
	ctx := context.Background()
	a := f.start(ctx, ci(0), "handbook", "A")
	f.waitForWait("handbook", true)
	b := f.start(ctx, ci(0), "handbook", "B")
	wantCode(t, (<-a).err, "superseded")
	waitFor(t, func() bool { return f.tls.orders() >= 2 })
	f.reservations(1)
	f.tls.setReady("handbook", true)
	if o := <-b; o.err != nil {
		t.Fatal(o.err)
	}
	f.serves("handbook", 0, "B")
	f.reservations(0)
}

func TestCommitFailureRollsTheRenameBack(t *testing.T) {
	f := withPreview(t)
	ctx := context.Background()
	o := f.start(ctx, ci(0), "handbook", "v2")
	f.waitForWait("handbook", true)
	// Publishing fails because the upload is gone.
	entries, err := os.ReadDir(f.Sites.StagingDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("%v %v", entries, err)
	}
	if err := os.RemoveAll(filepath.Join(f.Sites.StagingDir(), entries[0].Name())); err != nil {
		t.Fatal(err)
	}
	f.tls.setReady("handbook", true)
	if o := <-o; o.err == nil {
		t.Fatal("published a missing upload")
	}
	f.serves("docs", 0, "v1")
	f.serves("docs", 1, "preview")
	f.reservations(0)
}

func TestClosePreviewBeforeRegistration(t *testing.T) {
	f := newFixture(t)
	f.tls.onCheck = func(string) {
		if _, found, err := f.AuthorizePreviewDelete(t.Context(), ci(1), "_", 1); err != nil || found {
			t.Errorf("close before registration: found=%v err=%v", found, err)
		}
	}
	f.tls.setReady("docs", true)
	wantCode(t, (<-f.start(t.Context(), ci(1), "", "cancelled")).err, "superseded")
	f.noStaging()
}
