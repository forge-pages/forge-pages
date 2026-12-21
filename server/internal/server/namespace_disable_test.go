package server_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/api"
	"github.com/forge-pages/forge-pages/server/internal/auth"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// failingDeleter deletes projects until failAfter of them are gone, then fails.
type failingDeleter struct {
	next      namespaces.ProjectDeleter
	failAfter atomic.Int64
	calls     atomic.Int64
}

func (d *failingDeleter) DeleteProject(ctx context.Context, p db.Project) error {
	if d.calls.Add(1) > d.failAfter.Load() {
		return errors.New("the disk is full")
	}
	return d.next.DeleteProject(ctx, p)
}

func TestNamespaceDisablePartialDeletion(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "docs"})
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "spa"})

	// An API whose project deletions fail after the first one.
	s := e.srv
	deleter := &failingDeleter{next: s.Deploy}
	deleter.failAfter.Store(1)
	a := &api.API{
		Cfg: e.cfg, Store: s.Store, Accounts: s.Accounts, Perms: s.Perms, Deploy: s.Deploy, Domains: s.Domains,
		Namespaces: namespaces.New(s.Namespaces.Allowlist, s.Namespaces.Creds, deleter, slog.New(slog.DiscardHandler), e.clock.Now),
		Auth:       &auth.Authenticator{Accounts: s.Accounts, Verifier: s.Verifier, Store: s.Store, Now: e.clock.Now},
		Log:        slog.New(slog.DiscardHandler), Now: e.clock.Now,
	}
	ts := httptest.NewServer(a.Handler())
	t.Cleanup(ts.Close)
	healthy := e.url
	e.url = ts.URL

	path := apitypes.NamespacePath("fakeforge/acme", true)
	e.wantErr(e.call("DELETE", path, alice, nil, nil), 409, "partial_deletion")

	// One project is gone, the other and the namespace remain, so a retry can finish.
	e.url = healthy
	var left []apitypes.Project
	e.must(e.call("GET", "/api/v1/projects", alice, nil, &left))
	if len(left) != 1 {
		t.Fatalf("after the partial deletion: %+v", left)
	}
	var n apitypes.Namespace
	e.must(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), alice, nil, &n))

	// A failure before anything was deleted is the failure itself, not a partial deletion.
	e.url = ts.URL
	deleter.calls.Store(0)
	deleter.failAfter.Store(0)
	if err := e.call("DELETE", path, alice, nil, nil); err == nil || err.Code == "partial_deletion" || err.Status != 500 {
		t.Fatalf("a failure on the first project: %v", err)
	}

	e.url = healthy
	var res apitypes.NamespaceDisabled
	e.must(e.call("DELETE", path, alice, nil, &res))
	if res.Disabled != "fakeforge/acme" || res.DeletedProjects != 1 {
		t.Fatalf("retry %+v", res)
	}
	e.wantErr(e.call("GET", apitypes.NamespacePath("fakeforge/acme", false), alice, nil, nil), 404, "namespace_not_found")
}
