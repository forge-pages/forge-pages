package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// An account with one identity the forge no longer accepts still sees what its other identities
// may see: impact previews and filtered lists don't fail because of it.
func TestUnusableSecondIdentity(t *testing.T) {
	e := newEnv(t, "")
	dave := e.mustLogin("dave", "") // the instance admin, so alice's permissions come from the forge
	var inv apitypes.Invite
	e.must(e.call(http.MethodPost, apitypes.InvitesPath, dave, apitypes.InviteCreateRequest{}, &inv))
	alice := e.mustLogin("alice", inv.Code)
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "docs"})
	e.must(e.call(http.MethodPost, apitypes.InvitesPath, dave, apitypes.InviteCreateRequest{}, &inv))
	e.mustLogin("bob", inv.Code) // enables bob's personal namespace
	e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "private"})
	if _, err := e.loginAs("carol", "", alice); err != nil {
		t.Fatal(err)
	}
	e.ff.RevokeTokens("carol")
	e.clock.Advance(61 * time.Second) // past the permission cache

	var impact []wire.Impact
	e.must(e.call(http.MethodGet, "/api/v1/namespace-impact?namespace=fakeforge/acme", alice, nil, &impact))
	if len(impact) != 1 || impact[0].Name != "docs" {
		t.Fatalf("impact %+v", impact)
	}

	// alice can't read bob's private notes and carol's identity can't be asked: a filter that
	// matches nothing is still an empty page.
	var projects []apitypes.Project
	e.must(e.call(http.MethodGet, "/api/v1/projects?forge=elsewhere", alice, nil, &projects))
	if len(projects) != 0 {
		t.Fatalf("filtered projects %+v", projects)
	}
	e.must(e.call(http.MethodGet, "/api/v1/projects", alice, nil, &projects))
	if len(projects) != 1 || projects[0].Name != "docs" {
		t.Fatalf("projects %+v", projects)
	}

	// Member lists accept a namespace written like everywhere else.
	var members []apitypes.NamespaceMember
	e.must(e.call(http.MethodGet, "/api/v1/memberships?namespace=FakeForge/acme/", alice, nil, &members))
	if len(members) != 1 || members[0].Identity != "fakeforge/alice" {
		t.Fatalf("members %+v", members)
	}
	e.wantErr(e.call(http.MethodGet, "/api/v1/memberships?namespace=fakeforge", alice, nil, nil), 400, "invalid_namespace")
	e.wantErr(e.call(http.MethodGet, "/api/v1/memberships?namespace=fakeforge/nobody", alice, nil, nil), 404, "namespace_not_found")
}
