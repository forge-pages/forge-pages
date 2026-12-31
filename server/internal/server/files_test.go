package server_test

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/fakeforge"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// filesPath is the file API of a deployment; suffix is "" or "/content".
func filesPath(project string, id int64, suffix, path string) string {
	return fmt.Sprintf("/api/v1/projects/%s/deployments/%d/files%s?path=%s", project, id, suffix, url.QueryEscape(path))
}

// content downloads a file of a deployment.
func (e *env) content(token, path, byteRange string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, e.url+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp, string(b)
}

func fileNames(files []apitypes.DeploymentFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func TestDeploymentFilesListing(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	files := site{"index.html": "<h1>v1</h1>", "about.html": "", "zoo/deep/a.txt": "a", "assets/app.js": "js"}
	id := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, files).DeploymentID

	list := func(path, more string) (out wire.DeploymentFilePage) {
		t.Helper()
		e.must(e.call("GET", filesPath("docs", id, "", path)+more, alice, nil, &out))
		return out
	}
	root := list("", "")
	if got := fileNames(root.Items); !slices.Equal(got, []string{"assets", "zoo", "about.html", "index.html"}) || root.Total != 4 {
		t.Fatalf("root lists %v (total %d)", got, root.Total)
	}
	if d := root.Items[0]; d.Type != wire.DeploymentFileTypeDirectory || d.Size != nil || d.Name != "assets" {
		t.Errorf("folder %+v", d)
	}
	if f := root.Items[2]; f.Type != wire.DeploymentFileTypeFile || f.Size == nil || *f.Size != 0 {
		t.Errorf("empty file %+v", f)
	}
	for _, c := range []struct {
		path, more string
		want       []string
	}{
		{"zoo", "", []string{"zoo/deep"}},
		{"zoo/deep/", "", []string{"zoo/deep/a.txt"}},
		{"./assets", "", []string{"assets/app.js"}},
		{"", "&sort=size&order=desc", []string{"index.html", "about.html", "zoo", "assets"}},
		{"", "&q=ABOUT", []string{"about.html"}},
		{"", "&page_size=2&page=2", []string{"about.html", "index.html"}},
	} {
		if got := fileNames(list(c.path, c.more).Items); !slices.Equal(got, c.want) {
			t.Errorf("%q%s lists %v, want %v", c.path, c.more, got, c.want)
		}
	}
	e.wantErr(e.call("GET", filesPath("docs", id, "", "")+"&sort=type", alice, nil, nil), 400, "invalid_pagination")
}

// Whatever a file contains, the dashboard's origin never renders it.
func TestDeploymentFileContent(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	odd := "q\"uote\nü.txt"
	files := site{"index.html": "<script>alert(1)</script>", "x.svg": "<svg onload='alert(1)'/>", "empty": "", odd: "odd", "a.txt": "0123456789"}
	// The site's own header rules don't apply here.
	req := apitypes.DeployRequest{Config: repoconfig.Repo{Headers: []repoconfig.HeaderRule{
		{For: "/*", Set: map[string]string{"Content-Type": "text/html", "Content-Disposition": "inline"}},
	}}}
	id := e.mustDeploy(e.mint("acme/docs", main), req, files).DeploymentID

	for name, want := range files {
		resp, body := e.content(alice, filesPath("docs", id, "/content", name), "")
		if resp.StatusCode != http.StatusOK || body != want {
			t.Errorf("%q: %d %q", name, resp.StatusCode, body)
		}
		for k, v := range map[string]string{
			"Content-Type": "application/octet-stream", "X-Content-Type-Options": "nosniff",
			"Content-Security-Policy": "sandbox; default-src 'none'", "Cache-Control": "no-store",
		} {
			if got := resp.Header.Get(k); got != v {
				t.Errorf("%q: %s is %q, want %q", name, k, got, v)
			}
		}
		kind, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
		if err != nil || kind != "attachment" || params["filename"] != name {
			t.Errorf("%q: Content-Disposition %q", name, resp.Header.Get("Content-Disposition"))
		}
	}
	for _, c := range []struct {
		name, byteRange string
		status          int
		body, about     string
	}{
		{"a.txt", "bytes=0-3", 206, "0123", "bytes 0-3/10"},
		{"a.txt", "bytes=0-1048575", 206, "0123456789", "bytes 0-9/10"},
		{"empty", "bytes=0-1048575", 200, "", ""}, // nothing to cut
	} {
		resp, body := e.content(alice, filesPath("docs", id, "/content", c.name), c.byteRange)
		if resp.StatusCode != c.status || body != c.body || resp.Header.Get("Content-Range") != c.about {
			t.Errorf("%s %s: %d %q %q", c.name, c.byteRange, resp.StatusCode, body, resp.Header.Get("Content-Range"))
		}
	}
	if resp, _ := e.content(alice, filesPath("docs", id, "/content", "a.txt"), "bytes=50-"); resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("range beyond the end: %d", resp.StatusCode)
	}
}

// No path leads out of the deployment.
func TestDeploymentFilePaths(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	id := e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "1", "assets/app.js": "js"}).DeploymentID
	dir := e.srv.Deploy.Sites.Dir(id)
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The upload rejects links. Plant one to see that it wouldn't be followed.
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path   string
		status int
		code   string
	}{
		{"../" + fmt.Sprint(id) + "/index.html", 400, "invalid_path"},
		{"assets/../../x", 400, "invalid_path"},
		{"/etc/passwd", 400, "invalid_path"},
		{`assets\app.js`, 400, "invalid_path"},
		{"index.html\x00", 400, "invalid_path"},
		{"missing", 404, "file_not_found"},
		{"link", 404, "file_not_found"},
		{"index.html/more", 404, "file_not_found"},
		{strings.Repeat("a", 400), 404, "file_not_found"},
	} {
		for _, suffix := range []string{"", "/content"} {
			e.wantErr(e.call("GET", filesPath("docs", id, suffix, c.path), alice, nil, nil), c.status, c.code)
		}
	}
	e.wantErr(e.call("GET", filesPath("docs", id, "", "index.html"), alice, nil, nil), 400, "not_a_directory")
	e.wantErr(e.call("GET", filesPath("docs", id, "/content", "assets"), alice, nil, nil), 400, "not_a_file")
	e.wantErr(e.call("GET", filesPath("docs", id, "/content", ""), alice, nil, nil), 400, "not_a_file")
	var root wire.DeploymentFilePage
	e.must(e.call("GET", filesPath("docs", id, "", ""), alice, nil, &root))
	if got := fileNames(root.Items); !slices.Equal(got, []string{"assets", "index.html"}) {
		t.Errorf("a planted link is listed: %v", got)
	}

	// The files of a row that still exists are gone: a server fault, not the client's.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	e.wantErr(e.call("GET", filesPath("docs", id, "", ""), alice, nil, nil), 500, "internal")
}

func TestDeploymentFilesPermission(t *testing.T) {
	e := newEnv(t, "production:\n  keep_deployments: 2\n")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	session := map[string]string{}
	for _, u := range []string{"bob", "carol", "dave"} {
		var inv struct{ Code string }
		e.must(e.call("POST", "/api/v1/invites", alice, map[string]any{}, &inv))
		session[u] = e.mustLogin(u, inv.Code)
	}
	bob := session["bob"]
	deploy := func(ref string) int64 {
		return e.mustDeploy(e.mint("acme/docs", ref), apitypes.DeployRequest{}, site{"index.html": ref}).DeploymentID
	}
	ids := []int64{deploy(main), deploy(main), deploy(main)}
	oldPreview, preview := deploy(pr(4)), deploy(pr(4))

	// A policy for visitors doesn't matter: write permission does, on every retained deployment.
	e.putAccess(alice, "/api/v1/projects/docs/access/production", apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "correct horse"})
	e.putAccess(alice, "/api/v1/projects/docs/access/previews", apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
	for _, id := range []int64{ids[1], ids[2], preview} {
		for _, suffix := range []string{"", "/content"} {
			path := map[string]string{"": "", "/content": "index.html"}[suffix]
			e.must(e.call("GET", filesPath("docs", id, suffix, path), bob, nil, nil))
			// The repository is public, so carol and dave may read the project.
			for _, u := range []string{"carol", "dave"} {
				e.wantErr(e.call("GET", filesPath("docs", id, suffix, path), session[u], nil, nil), 403, "forbidden")
			}
			e.wantErr(e.call("GET", filesPath("docs", id, suffix, path), "", nil, nil), 401, "unauthenticated")
			e.wantErr(e.call("GET", filesPath("docs", id, suffix, path), e.mint("acme/docs", main), nil, nil), 403, "session_required")
		}
	}
	var tok struct{ Token string }
	e.must(e.call("POST", "/api/v1/projects/docs/tokens", alice, map[string]any{"scopes": []string{"production:read", "preview:read"}}, &tok))
	e.wantErr(e.call("GET", filesPath("docs", ids[2], "", ""), tok.Token, nil, nil), 403, "session_required")

	// Retention removed these, and the GC their files.
	for _, id := range []int64{ids[0], oldPreview} {
		e.wantErr(e.call("GET", filesPath("docs", id, "", ""), bob, nil, nil), 404, "deployment_not_found")
	}

	// A deployment is only found under its own project, and a hidden project not at all.
	e.enable(bob, "fakeforge/bob")
	notes := e.mustDeploy(e.mint("bob/notes", main), apitypes.DeployRequest{}, site{"index.html": "private"}).DeploymentID
	e.wantErr(e.call("GET", filesPath("docs", notes, "", ""), bob, nil, nil), 404, "deployment_not_found")
	e.wantErr(e.call("GET", filesPath("notes", notes, "", ""), session["dave"], nil, nil), 404, "project_not_found")

	// The capability says the same, and only what is served has an address.
	for _, c := range []struct {
		id   int64
		url  string
		user string
		view bool
	}{
		{ids[2], e.siteURL(docs), "bob", true},
		{ids[1], "", "bob", true},
		{preview, e.siteURL("pr-4." + docs), "carol", false},
	} {
		var d apitypes.Deployment
		e.must(e.call("GET", fmt.Sprintf("/api/v1/projects/docs/deployments/%d", c.id), session[c.user], nil, &d))
		if d.SiteURL != c.url || d.Capabilities.ViewFiles != c.view {
			t.Errorf("deployment %d for %s: site %q, view_files %v", c.id, c.user, d.SiteURL, d.Capabilities.ViewFiles)
		}
	}

	// Losing write permission on the forge ends it within the permission cache's lifetime.
	e.ff.UpdateState(func(s *fakeforge.State) {
		for i := range s.Repos {
			if s.Repos[i].Name == "docs" {
				s.Repos[i].Permissions["bob"] = "read"
			}
		}
	})
	e.clock.Advance(61 * time.Second)
	e.wantErr(e.call("GET", filesPath("docs", ids[2], "", ""), bob, nil, nil), 403, "forbidden")
}
