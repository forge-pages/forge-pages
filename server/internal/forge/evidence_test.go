package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// fixture answers GET paths (with query) with canned JSON; anything else is 404.
func fixture(t *testing.T, typ string, routes map[string]string, status map[string]int) Forge {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.RequestURI()
		if s, ok := status[key]; ok {
			w.WriteHeader(s)
			return
		}
		body, ok := routes[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return New(config.Forge{Host: "forge.test", Type: typ, URL: ts.URL, APIURL: ts.URL}, ts.Client())
}

func TestGitLabEvidence(t *testing.T) {
	const project = `{"id": 1, "path_with_namespace": "g/p", "visibility": "%s", "namespace": {"id": 2, "full_path": "g"}, "permissions": %s}`
	sprintf := func(vis, perms string) string { return fmt.Sprintf(project, vis, perms) }
	member := "/projects/1/members/all/7"
	for _, tt := range []struct {
		name    string
		routes  map[string]string
		status  map[string]int
		want    bool
		wantErr bool
	}{
		{"project reporter", map[string]string{"/projects/1": sprintf("private", `{"project_access": {"access_level": 20}}`)}, nil, true, false},
		{"group developer", map[string]string{"/projects/1": sprintf("internal", `{"group_access": {"access_level": 30}}`)}, nil, true, false},
		{"inherited member", map[string]string{
			"/projects/1": sprintf("public", `{}`), member: `{"access_level": 20, "state": "active"}`,
		}, nil, true, false},
		{"guest member", map[string]string{
			"/projects/1": sprintf("public", `{"project_access": {"access_level": 10}}`), member: `{"access_level": 10, "state": "active"}`,
		}, nil, false, false},
		{"blocked member", map[string]string{
			"/projects/1": sprintf("internal", `{}`), member: `{"access_level": 30, "state": "blocked"}`,
		}, nil, false, false},
		{"visibility only", map[string]string{"/projects/1": sprintf("public", `{}`)}, nil, false, false},
		{"members unavailable", map[string]string{"/projects/1": sprintf("public", `{}`)}, map[string]int{member: 502}, false, true},
	} {
		f := fixture(t, config.ForgeGitLab, tt.routes, tt.status)
		repo, err := f.RepoAccess(context.Background(), "tok", User{ID: "7", Username: "u"}, "1")
		if (err != nil) != tt.wantErr || (err == nil && repo.ExplicitRead != tt.want) {
			t.Errorf("%s: explicit %v, err %v", tt.name, repo.ExplicitRead, err)
		}
	}
}

func TestForgejoEvidence(t *testing.T) {
	repo := func(private, internal, push, pull bool, owner string) string {
		return fmt.Sprintf(`{"id": 1, "name": "r", "full_name": "org/r", "private": %v, "internal": %v, "owner": {"id": %s, "login": "org"},
			"permissions": {"admin": false, "push": %v, "pull": %v}}`, private, internal, owner, push, pull)
	}
	collab := "/repos/org/r/collaborators/u"
	teams := "/user/teams?limit=50&page=1"
	for _, tt := range []struct {
		name    string
		routes  map[string]string
		status  map[string]int
		want    bool
		wantErr bool
	}{
		{"owner", map[string]string{"/repositories/1": repo(false, false, false, true, "7")}, nil, true, false},
		{"writer", map[string]string{"/repositories/1": repo(false, false, true, true, "2")}, nil, true, false},
		{"private reader", map[string]string{"/repositories/1": repo(true, false, false, true, "2")}, nil, true, false},
		{"collaborator on a public repo", map[string]string{"/repositories/1": repo(false, false, false, true, "2")}, map[string]int{collab: 204}, true, false},
		{"team with all repositories", map[string]string{
			"/repositories/1": repo(true, true, false, true, "2"),
			teams:             `[{"id": 5, "permission": "read", "includes_all_repositories": true, "organization": {"id": 2, "username": "org"}}]`,
		}, nil, true, false},
		{"team with the repository", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "none", "units_map": {"repo.code": "read"}, "organization": {"id": 2, "username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, true, false},
		{"admin team", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "admin", "organization": {"id": 2, "username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, true, false},
		{"legacy read team", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "read", "units": ["repo.code", "repo.issues"], "organization": {"username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, true, false},
		{"team without code access", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "none", "units_map": {"repo.code": "none", "repo.issues": "write"}, "organization": {"id": 2, "username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, false, false},
		{"legacy team without the code unit", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "write", "units": ["repo.issues"], "organization": {"id": 2, "username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, false, false},
		{"team of another organization with the same name", map[string]string{
			"/repositories/1": repo(false, false, false, true, "2"),
			teams:             `[{"id": 6, "permission": "read", "includes_all_repositories": true, "organization": {"id": 99, "username": "org"}}]`,
		}, map[string]int{"/teams/6/repos/org/r": 200}, false, false},
		{"visibility only", map[string]string{"/repositories/1": repo(false, false, false, true, "2"), teams: `[]`}, nil, false, false},
		{"internal visibility only", map[string]string{"/repositories/1": repo(true, true, false, true, "2"), teams: `[]`}, nil, false, false},
		{"collaborators unavailable", map[string]string{"/repositories/1": repo(false, false, false, true, "2")}, map[string]int{collab: 500}, false, true},
	} {
		f := fixture(t, config.ForgeForgejo, tt.routes, tt.status)
		r, err := f.RepoAccess(context.Background(), "tok", User{ID: "7", Username: "u"}, "1")
		if (err != nil) != tt.wantErr || (err == nil && r.ExplicitRead != tt.want) {
			t.Errorf("%s: explicit %v, err %v", tt.name, r.ExplicitRead, err)
		}
	}
}

func TestGitHubTeamOwnerID(t *testing.T) {
	repo := `{"id": 1, "name": "r", "full_name": "org/r", "private": false, "visibility": "public",
		"owner": {"id": 2, "login": "org", "type": "Organization"}, "permissions": {"pull": true}}`
	for _, tt := range []struct {
		name, orgID string
		want        bool
	}{{"same organization", "2", true}, {"reused login", "99", false}} {
		f := fixture(t, config.ForgeGitHub, map[string]string{
			"/repositories/1": repo,
			"/user/repos?affiliation=owner,collaborator&per_page=100&page=1": `[]`,
			"/user/teams?per_page=100&page=1":                                `[{"slug": "t", "organization": {"id": ` + tt.orgID + `, "login": "org"}}]`,
		}, map[string]int{"/orgs/org/teams/t/repos/org/r": 204})
		r, err := f.RepoAccess(context.Background(), "tok", User{ID: "7", Username: "u"}, "1")
		if err != nil || r.ExplicitRead != tt.want {
			t.Errorf("%s: explicit %v, err %v", tt.name, r.ExplicitRead, err)
		}
	}
}

// Running out of pages is an error, not a denial, unless another check finds access.
func TestGitHubEvidenceIncomplete(t *testing.T) {
	repo := `{"id": 1, "name": "r", "full_name": "org/r", "private": false, "visibility": "public",
		"owner": {"id": 2, "login": "org", "type": "Organization"}, "permissions": {"pull": true}}`
	full := "["
	for i := range 100 {
		if i > 0 {
			full += ","
		}
		full += fmt.Sprintf(`{"id": %d}`, 1000+i)
	}
	full += "]"
	for _, tt := range []struct {
		name    string
		teams   string
		want    bool
		wantErr error
	}{
		{"no other evidence", `[]`, false, ErrEvidenceIncomplete},
		{"team grant", `[{"slug": "t", "organization": {"id": 2, "login": "org"}}]`, true, nil},
	} {
		routes := map[string]string{"/repositories/1": repo, "/user/teams?per_page=100&page=1": tt.teams}
		for page := 1; page <= maxEvidencePages; page++ {
			routes[fmt.Sprintf("/user/repos?affiliation=owner,collaborator&per_page=100&page=%d", page)] = full
		}
		f := fixture(t, config.ForgeGitHub, routes, map[string]int{"/orgs/org/teams/t/repos/org/r": 204})
		r, err := f.RepoAccess(context.Background(), "tok", User{ID: "7", Username: "u"}, "1")
		if !errors.Is(err, tt.wantErr) || (err == nil && r.ExplicitRead != tt.want) {
			t.Errorf("%s: explicit %v, err %v", tt.name, r.ExplicitRead, err)
		}
	}
}
