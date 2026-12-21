package apitypes

import (
	"encoding/json"
	"testing"
)

func TestPaths(t *testing.T) {
	for got, want := range map[string]string{
		ProjectPath("github.com/acme/docs"):                "/api/v1/projects/github.com%2Facme%2Fdocs",
		ProjectPreviewPath(CurrentRepoProject, 42):         "/api/v1/projects/_/previews/42",
		ProjectTokensPath("docs"):                          "/api/v1/projects/docs/tokens",
		ProjectDomainRecheckPath("docs"):                   "/api/v1/projects/docs/domain/recheck",
		NamespacePath("/gitlab.com/acme/web team/", false): "/api/v1/namespaces/gitlab.com/acme/web%20team",
		NamespacePath("github.com/acme", true):             "/api/v1/namespaces/github.com/acme?delete_projects=true",
		MemberPath("github.com/acme", "github.com/bob"):    "/api/v1/memberships/github.com/acme?identity=github.com%2Fbob",
		TokenPath(3):      "/api/v1/tokens/3",
		MeIdentityPath(2): "/api/v1/me/identities/2",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestPreviewEnvironment(t *testing.T) {
	if PreviewEnvironment(42) != "pr-42" {
		t.Fatal(PreviewEnvironment(42))
	}
	for env, want := range map[string]int{"pr-42": 42, "production": 0, "pr-": 0, "pr-x": 0, "pr-0": 0} {
		if n, ok := ParsePreviewEnvironment(env); n != want || ok != (want > 0) {
			t.Errorf("ParsePreviewEnvironment(%q) = %d, %v", env, n, ok)
		}
	}
}

// TestMapShapes checks that types standing in for maps the server encodes today produce the
// same bytes (encoding/json sorts map keys; these types declare their fields in that order).
func TestMapShapes(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{LoginPoll{Status: LoginPending}, `{"status":"pending"}`},
		{LoginPoll{Status: LoginDone, Linked: true, Account: &Account{ID: 1}}, `{"account":{"created_at":"0001-01-01T00:00:00Z","id":1,"name":"","role":""},"linked":true,"status":"done"}`},
		{PreviewDeleted{}, `{"deleted":false}`},
		{PreviewDeleted{Deleted: true, Project: "docs", Environment: "pr-1"}, `{"deleted":true,"environment":"pr-1","project":"docs"}`},
		{NamespaceDisabled{DeletedProjects: 2, Disabled: "github.com/acme"}, `{"deleted_projects":2,"disabled":"github.com/acme"}`},
		{DomainStatus{Project: "docs"}, `{"domains":null,"project":"docs"}`},
		{ServerInfo{Version: "1"}, `{"audience":"","base_domain":"","managed_tls":false,"public_url":"","unclaimed":false,"version":"1","web_enabled":false}`},
		{RollbackRequest{}, `{}`},
		{UserPatch{}, `{}`},
	} {
		b, err := json.Marshal(tc.v)
		if err != nil || string(b) != tc.want {
			t.Errorf("%T: %s, %v; want %s", tc.v, b, err, tc.want)
		}
	}
}
