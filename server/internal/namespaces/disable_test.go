package namespaces

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// flakyDeleter fails the deletion of one project; the others are deleted.
type flakyDeleter struct {
	st   *store.Store
	fail string
}

func (d *flakyDeleter) DeleteProject(ctx context.Context, p db.Project) error {
	if p.Name == d.fail {
		return errors.New("storage unavailable")
	}
	return store.DeleteProject(ctx, d.st.Queries, p.ID, time.Now().Unix())
}

func projectNames(t *testing.T, s *Service, ns db.Namespace) []string {
	t.Helper()
	ps, err := s.ProjectsIn(t.Context(), ns)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range ps {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return names
}

// A cascading deletion that fails part way reports what it deleted, keeps the namespace enabled
// and can be retried (spec 12.5).
func TestDisablePartialCascade(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	admin, err := st.CreateAccount(ctx, db.CreateAccountParams{Name: "alice", Role: accounts.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	const host = "github.example"
	ns, err := st.UpsertNamespace(ctx, db.UpsertNamespaceParams{Forge: host, ForgeNamespaceID: "7", Path: "acme", Kind: forge.KindOrg, EnabledBy: &admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"a", "b", "c"} {
		if _, err := st.CreateProject(ctx, db.CreateProjectParams{Forge: host, ForgeRepoID: string(rune('1' + i)), RepoPath: "acme/" + name, NamespaceID: "7", NamespacePath: "acme", Name: name, ProductionBranch: "main"}); err != nil {
			t.Fatal(err)
		}
	}
	forges := forge.Registry{host: forge.New(config.Forge{Host: host, Type: config.ForgeGitHub}, nil)}
	deleter := &flakyDeleter{st: st, fail: "b"}
	// This admin has no identity on the forge, so what is stored counts.
	s := New(&Allowlist{Store: st, Forges: forges}, &creds.Service{Store: st, Forges: forges}, deleter, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)

	n, err := s.Disable(ctx, admin, host+"/acme", true)
	if err == nil || n != 1 {
		t.Fatalf("deleted %d, err %v; want 1 and an error", n, err)
	}
	if got := projectNames(t, s, ns); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("remaining projects %v", got)
	}
	if _, err := s.enabled(ctx, host+"/acme"); err != nil {
		t.Fatalf("namespace disabled despite the failure: %v", err)
	}

	deleter.fail = ""
	if n, err = s.Disable(ctx, admin, host+"/acme", true); err != nil || n != 2 {
		t.Fatalf("retry deleted %d, err %v", n, err)
	}
	if _, err := s.enabled(ctx, host+"/acme"); err == nil {
		t.Fatal("namespace still enabled after the retry")
	}
}

// A GitLab group's impact includes its subgroups' projects, not those of a sibling sharing the
// prefix.
func TestProjectsInNestedGitLabGroups(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const host = "gitlab.example"
	for i, p := range []struct{ name, ns, nsID string }{
		{"top", "acme", "10"}, {"web", "acme/web", "11"}, {"deep", "acme/web/docs", "12"}, {"other", "acme-other", "13"},
	} {
		if _, err := st.CreateProject(ctx, db.CreateProjectParams{Forge: host, ForgeRepoID: string(rune('1' + i)), RepoPath: p.ns + "/" + p.name, NamespaceID: p.nsID, NamespacePath: p.ns, Name: p.name, ProductionBranch: "main"}); err != nil {
			t.Fatal(err)
		}
	}
	allowlist := &Allowlist{Store: st, Forges: forge.Registry{host: forge.New(config.Forge{Host: host, Type: config.ForgeGitLab}, nil)}}
	s := New(allowlist, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	if got := projectNames(t, s, db.Namespace{Forge: host, ForgeNamespaceID: "10", Path: "acme"}); !slices.Equal(got, []string{"deep", "top", "web"}) {
		t.Fatalf("projects in acme: %v", got)
	}
	if got := projectNames(t, s, db.Namespace{Forge: host, ForgeNamespaceID: "11", Path: "acme/web"}); !slices.Equal(got, []string{"deep", "web"}) {
		t.Fatalf("projects in acme/web: %v", got)
	}
}
