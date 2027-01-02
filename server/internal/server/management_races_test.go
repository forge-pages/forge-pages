package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Forge tokens discarded or replaced while the forge refreshes them aren't written back.
func TestTokenRefreshRaces(t *testing.T) {
	e := newEnv(t, "")
	// Runs once, before the forge answers the next token request.
	var meanwhile atomic.Pointer[func()]
	ff := e.forge.h
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access_token") {
			if f := meanwhile.Swap(nil); f != nil {
				(*f)()
			}
		}
		ff.ServeHTTP(w, r)
	})
	alice := e.mustLogin("alice", "")
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, alice, nil, &me))
	stored := func() db.ForgeIdentity {
		t.Helper()
		ident, err := e.srv.Store.GetIdentityByID(t.Context(), me.Identities[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return ident
	}
	// refresh asks for a token of the stored identity after it expired.
	refresh := func(during func()) (string, error) {
		if _, err := e.srv.Store.DB.ExecContext(t.Context(), "UPDATE forge_identities SET token_expiry = 1"); err != nil {
			t.Fatal(err)
		}
		ident := stored()
		meanwhile.Store(&during)
		cred, err := e.srv.Accounts.Creds.IdentityToken(t.Context(), ident)
		return cred.Token, err
	}
	open := func(ident db.ForgeIdentity) string {
		t.Helper()
		token, err := e.srv.Accounts.Box.Open(ident.AccessToken)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	before := open(stored())
	if got, err := refresh(func() {}); err != nil || got == before || got != open(stored()) {
		t.Fatalf("plain refresh: %v", err)
	}
	if got, err := refresh(func() { e.mustLogin("alice", "") }); err != nil || got != open(stored()) {
		t.Fatalf("refresh during another login: not the token that login stored (%v)", err)
	}
	_, err := refresh(func() {
		if err := e.srv.Accounts.RevokeSessions(t.Context(), me.Account.ID, 0); err != nil {
			t.Error(err)
		}
	})
	if err == nil || !strings.Contains(err.Error(), "no stored token") {
		t.Fatalf("refresh during a revocation: %v", err)
	}
	if ident := stored(); ident.AccessToken != nil || ident.RefreshToken != nil {
		t.Fatal("the refresh stored forge tokens after every session was revoked")
	}
}

// Two sessions that sign each other out leave no session, so no forge token either.
func TestSessionsRevokingEachOther(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.mustLogin("alice", "")
	var me apitypes.Me
	e.must(e.call("GET", apitypes.MePath, alice, nil, &me))
	sessions, err := e.srv.Store.ListSessions(t.Context(), db.ListSessionsParams{AccountID: me.Account.ID, Now: e.clock.Now().Unix()})
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions %+v, %v", sessions, err)
	}
	// Both requests were authenticated before either revoked anything.
	for i, keep := range sessions {
		if err := e.srv.Accounts.RevokeSessions(t.Context(), me.Account.ID, keep.ID); err != nil {
			t.Fatal(err)
		}
		ident, err := e.srv.Store.GetIdentityByID(t.Context(), me.Identities[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if kept := ident.AccessToken != nil; kept != (i == 0) {
			t.Fatalf("after revocation %d: forge token kept %v", i+1, kept)
		}
	}
}

// A storage failure is not an expired session: the dashboard must not sign the person out.
func TestBrowserSessionStorageFailure(t *testing.T) {
	e := newEnv(t, "web: { enabled: true }")
	browser, _ := browserLogin(t, e, "alice")
	session := func(want int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.url+"/api/v1/auth/session", nil)
		browserJSON(t, browser, req, want, nil)
	}
	rename := func(from, to string) {
		t.Helper()
		if _, err := e.srv.Store.DB.ExecContext(t.Context(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("sessions", "sessions_gone")
	session(http.StatusInternalServerError)
	req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/auth/browser", strings.NewReader(`{"forge":"fakeforge","intent":"login"}`))
	req.Header.Set("Origin", e.url)
	req.Header.Set("Content-Type", "application/json")
	browserJSON(t, browser, req, http.StatusInternalServerError, nil)
	rename("sessions_gone", "sessions")
	session(http.StatusOK)
}

// An invite can't be redeemed at the moment it expires, so it is listed as expired then.
func TestInviteExpiresOnTheSecond(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.must(e.call("POST", apitypes.InvitesPath, alice, apitypes.InviteCreateRequest{Expires: "1h"}, nil))
	e.clock.Advance(time.Hour)
	var invites []apitypes.Invite
	e.must(e.call("GET", apitypes.InvitesPath+"?q=expired", alice, nil, &invites))
	if len(invites) != 1 || invites[0].Status != apitypes.InviteExpired {
		t.Fatalf("invites %+v", invites)
	}
}

// Disabling a namespace with its projects goes by where repositories are now, and so does its preview.
func TestDisableLeavesMovedProjects(t *testing.T) {
	const moved, gone = "docs.pages.localhost", "spa.pages.localhost"
	for _, user := range []string{"alice", "bob"} { // the instance admin, and an owner on the forge
		t.Run(user, func(t *testing.T) {
			e := newEnv(t, "")
			var refreshes atomic.Int64
			ff := e.forge.h
			e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/access_token") {
					refreshes.Add(1)
				}
				ff.ServeHTTP(w, r)
			})
			sessions := map[string]string{"alice": e.mustLogin("alice", "")}
			e.ff.UpdateState(func(st *fakeforge.State) { st.Orgs[0].Owners = []string{"alice", "bob"} })
			var invite apitypes.Invite
			e.must(e.call("POST", apitypes.InvitesPath, sessions["alice"], apitypes.InviteCreateRequest{}, &invite))
			sessions["bob"] = e.mustLogin("bob", invite.Code)
			e.enable(sessions["alice"], "fakeforge/acme")
			e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "docs"})
			e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "spa"})
			e.ff.UpdateState(func(st *fakeforge.State) {
				st.Orgs = append(st.Orgs, fakeforge.Org{ID: 102, Login: "globex", Owners: []string{"carol"}})
				for i := range st.Repos {
					if st.Repos[i].Name == "docs" {
						st.Repos[i].Owner = "globex"
					}
				}
			})
			var impact wire.ImpactPage
			e.must(e.call("GET", "/api/v1/namespace-impact?namespace="+url.QueryEscape("fakeforge/acme"), sessions[user], nil, &impact))
			if impact.Total != 1 || impact.Items[0].Name != "spa" {
				t.Fatalf("impact %+v", impact)
			}
			// The lookups run side by side, but share one refresh of an expired forge token.
			if _, err := e.srv.Store.DB.ExecContext(t.Context(), "UPDATE forge_identities SET token_expiry = 1"); err != nil {
				t.Fatal(err)
			}
			refreshes.Store(0)
			e.must(e.call("DELETE", "/api/v1/namespaces/fakeforge/acme?delete_projects=true", sessions[user], nil, nil))
			if n := refreshes.Load(); n != 1 {
				t.Fatalf("refreshed the forge token %d times", n)
			}
			if code, _ := e.body(moved, "/"); code != http.StatusOK {
				t.Fatalf("deleted a project whose repository had moved away: %d", code)
			}
			if code, _ := e.body(gone, "/"); code != http.StatusNotFound {
				t.Fatalf("the namespace's own project still serves: %d", code)
			}
		})
	}
}

// Linking an identity that owns a namespace offers to enable it at once, and unlinking it stops that.
func TestCanEnableFollowsIdentities(t *testing.T) {
	e := newEnv(t, "")
	e.ff.UpdateState(func(st *fakeforge.State) {
		st.Orgs[0].Owners = []string{"carol"}
		for i := range st.Repos {
			if st.Repos[i].Owner == "acme" && st.Repos[i].Name == "docs" {
				st.Repos[i].Permissions = map[string]string{"alice": "admin"}
			}
		}
	})
	admin := e.mustLogin("alice", "")
	canEnable := func(want bool) {
		t.Helper()
		var repos wire.RepositoryPage
		e.must(e.call("GET", "/api/v1/repositories?q=acme/docs", admin, nil, &repos))
		if len(repos.Items) != 1 || repos.Items[0].CanEnable != want {
			t.Fatalf("want can_enable %v: %+v", want, repos.Items)
		}
	}
	canEnable(false)
	if _, err := e.loginAs("carol", "", admin); err != nil {
		t.Fatal(err)
	}
	canEnable(true)
}

// The overview asks for deployed previews only, so pending overrides can't crowd them out of its page.
func TestDeployedPreviewsFilter(t *testing.T) {
	e, alice := protectedSetup(t)
	for n := int64(1); n <= 2; n++ { // 3 and 4 are deployed
		e.putAccess(alice, projectPreviewAccessPath("docs", n), apitypes.AccessUpdate{Mode: "public"})
	}
	list := func(query string) apitypes.Page[apitypes.Preview] {
		t.Helper()
		var p apitypes.Page[apitypes.Preview]
		e.must(e.call("GET", "/api/v1/projects/docs/previews?"+query, alice, nil, &p))
		return p
	}
	all, deployed := list(""), list("deployed=true&page_size=1")
	if all.Total != deployed.Total+2 || len(deployed.Items) != 1 || deployed.Items[0].URL == "" {
		t.Fatalf("all %+v, deployed %+v", all, deployed)
	}
}

// A list with public previews asks whether the repository is private once, even when the forge can't say
// and there is nothing to cache.
func TestPreviewListLooksUpPrivacyOnce(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	for n := 1; n <= 3; n++ {
		e.mustDeploy(e.mint("acme/docs", pr(n)), apitypes.DeployRequest{}, site{"index.html": "preview"})
	}
	var lookups atomic.Int64
	ff := e.forge.h
	e.forge.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only this lookup is anonymous.
		if strings.Contains(r.URL.Path, "/repositories/") && r.Header.Get("Authorization") == "" {
			lookups.Add(1)
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		ff.ServeHTTP(w, r)
	})
	e.clock.Advance(time.Hour) // past what the deploys cached
	var previews []apitypes.Preview
	e.must(e.call("GET", "/api/v1/projects/docs/previews", alice, nil, &previews))
	if n := lookups.Load(); len(previews) != 3 || n != 1 {
		t.Fatalf("%d previews took %d lookups", len(previews), n)
	}
}
