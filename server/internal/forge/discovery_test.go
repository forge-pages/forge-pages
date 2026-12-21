package forge

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// Each adapter pages through the repositories the token's user can access, with the namespace
// (nested on GitLab) and the user's permission.
func TestDiscoveryAdapters(t *testing.T) {
	for _, c := range []struct {
		kind, path, query, body string
		want                    Repo
	}{
		{
			config.ForgeGitHub, "/user/repos", "per_page=100&page=2",
			`[{"id": 5, "full_name": "acme/docs", "owner": {"id": 9, "login": "acme"}, "permissions": {"push": true, "pull": true}}]`,
			Repo{ID: "5", Path: "acme/docs", NamespaceID: "9", NamespacePath: "acme", Permission: Write},
		},
		{
			config.ForgeGitLab, "/projects", "membership=true&per_page=100&page=2",
			`[{"id": 6, "path_with_namespace": "acme/web/docs", "namespace": {"id": 11, "full_path": "acme/web", "kind": "group"}, "permissions": {"group_access": {"access_level": 40}}}]`,
			Repo{ID: "6", Path: "acme/web/docs", NamespaceID: "11", NamespacePath: "acme/web", Permission: Admin},
		},
		{
			config.ForgeForgejo, "/user/repos", "limit=50&page=2",
			`[{"id": 7, "full_name": "acme/site", "owner": {"id": 3, "username": "acme"}, "permissions": {"pull": true}}]`,
			Repo{ID: "7", Path: "acme/site", NamespaceID: "3", NamespacePath: "acme", Permission: Read},
		},
	} {
		t.Run(c.kind, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != c.path || r.URL.RawQuery != c.query || r.Header.Get("Authorization") == "" {
					http.Error(w, fmt.Sprintf("unexpected %s?%s", r.URL.Path, r.URL.RawQuery), http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, c.body)
			}))
			defer srv.Close()
			f, ok := New(config.Forge{Host: "forge.example", Type: c.kind, APIURL: srv.URL}, srv.Client()).(Discovery)
			if !ok {
				t.Fatal("no discovery")
			}
			got, err := f.Repositories(t.Context(), "token", 2)
			if err != nil || len(got) != 1 || got[0] != c.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}
