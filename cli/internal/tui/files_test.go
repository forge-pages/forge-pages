package tui

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

const filesAPI = "GET /api/v1/projects/docs-acme/deployments/9/files"

// withFiles gives deployment 9 files and opens it in a new empty folder, which it returns. bodies are
// the contents by request.
func (h *harness) withFiles(bodies map[string]io.Reader) string {
	h.t.Helper()
	dir, err := filepath.EvalSymlinks(h.t.TempDir())
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Chdir(dir)
	h.withDeployments()
	h.c.responses[filesAPI] = []map[string]any{
		{"name": "guides", "path": "guides", "type": "directory"},
		{"name": "index.html", "path": "index.html", "type": "file", "size": 2048},
	}
	h.c.responses[filesAPI+"?path=guides"] = []map[string]any{
		{"name": "deep", "path": "guides/deep", "type": "directory"},
		{"name": "a.txt", "path": "guides/a.txt", "type": "file", "size": 5},
	}
	h.c.responses[filesAPI+"?path=guides%2Fdeep"] = []map[string]any{}
	h.m.opts.Client = api.New("https://pages.test", api.WithToken("session"), api.WithTransport(contents{h.c, bodies}))
	h.press("enter", "2")
	h.selectRow("9")
	h.press("enter", "2")
	return dir
}

// contents answers downloads, and leaves the rest to the fake client.
type contents struct {
	*fakeClient
	bodies map[string]io.Reader
}

func (c contents) RoundTrip(req *http.Request) (*http.Response, error) {
	if b, ok := c.bodies[req.URL.Query().Get("path")]; ok && strings.HasSuffix(req.URL.Path, "/files/content") {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(b), Header: http.Header{}, Request: req}, nil
	}
	return c.fakeClient.RoundTrip(req)
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestFiles(t *testing.T) {
	h := newHarness(t, "member")
	h.withFiles(nil)
	h.wantView("guides/", "index.html", "2.0 KiB", "Deployment 9", "download")
	h.selectRow("guides/")
	h.press("enter")
	h.wantView("Deployment 9 › guides", "deep/", "a.txt", "5 B")
	h.press("enter")
	h.wantView("guides › deep", "This folder is empty.")

	// Each folder leads back to its parent, with the cursor where it was.
	h.press("esc")
	h.wantView("a.txt")
	h.press("esc")
	h.wantView("index.html")
	if r, _ := h.m.current().selected(); r.key != "guides" {
		t.Fatalf("selected %q", r.key)
	}

	// There is nothing below a file.
	h.selectRow("index.html")
	depth := len(h.m.stack)
	h.press("enter")
	if len(h.m.stack) != depth {
		t.Fatal("opened a file as a folder")
	}
}

func TestDownload(t *testing.T) {
	h := newHarness(t, "member")
	bodies := map[string]io.Reader{"guides/a.txt": strings.NewReader("first")}
	dir := h.withFiles(bodies)
	h.selectRow("guides/")
	h.press("d")
	if !h.m.statusErr || !strings.Contains(h.m.status, "only files") {
		t.Fatalf("status %q", h.m.status)
	}
	h.press("enter")
	h.selectRow("a.txt")
	h.press("d")
	saved := func(want string) {
		t.Helper()
		if h.m.dialog != nil || h.m.busy != 0 {
			t.Fatalf("dialog %T, busy %d", h.m.dialog, h.m.busy)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(b) != want {
			t.Fatalf("saved %q, %v", b, err)
		}
	}
	saved("first")
	if h.m.statusErr || h.m.status != "Saved a.txt to "+dir {
		t.Fatalf("status %q", h.m.status)
	}

	// It asks before it replaces a file.
	bodies["guides/a.txt"] = strings.NewReader("second")
	h.press("d")
	h.wantView("a.txt already exists", "y yes", "n no") // the folder decides where the rest wraps
	h.press("n")
	saved("first")
	h.press("d", "y")
	saved("second")

	// A failed one leaves the old file, and no partial one.
	bodies["guides/a.txt"] = io.MultiReader(strings.NewReader("thi"), iotest.ErrReader(io.ErrUnexpectedEOF))
	h.press("d", "y")
	saved("second")
	if !h.m.statusErr || !strings.Contains(h.m.status, "interrupted") {
		t.Fatalf("status %q", h.m.status)
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{"a.txt"}) {
		t.Fatalf("folder holds %q", names)
	}
}

func TestCancelDownload(t *testing.T) {
	h := newHarness(t, "member")
	r, w := io.Pipe()
	dir := h.withFiles(map[string]io.Reader{"index.html": r})
	h.selectRow("index.html")
	h.press("d")
	if _, err := w.Write([]byte("half")); err != nil { // returns once the download has read it
		t.Fatal(err)
	}
	h.wantView("Saving index.html (2.0 KiB) to", "esc to cancel")
	d, ok := h.m.dialog.(*waitDialog)
	if !ok {
		t.Fatalf("dialog %T", h.m.dialog)
	}
	// The real transport ends the body when the request is cancelled.
	cancel := d.cancel
	d.cancel = func() { cancel(); _ = w.CloseWithError(http.ErrBodyReadAfterClose) }
	h.press("esc")
	h.m.saving.Lock() // the download has ended
	defer h.m.saving.Unlock()
	if names := dirNames(t, dir); len(names) != 0 {
		t.Fatalf("folder holds %q", names)
	}
}

func TestHostileFileNames(t *testing.T) {
	h := newHarness(t, "member")
	dir := h.withFiles(map[string]io.Reader{"../../evil\x1b[2J": strings.NewReader("x")})
	h.c.responses[filesAPI] = []map[string]any{
		{"name": "\x1b]0;owned\a\u202e", "path": "dir", "type": "directory"},
		{"name": "harmless", "path": "../../evil\x1b[2J", "type": "file", "size": 1},
		{"name": "..", "path": "..", "type": "file", "size": 1},
	}
	h.c.responses[filesAPI+"?path=dir"] = []map[string]any{}
	clean := func() {
		t.Helper()
		if v := h.m.View(); strings.Contains(v, "\x1b]0") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\u202e") {
			t.Fatalf("raw escape sequence:\n%q", v)
		}
	}
	h.press("r")
	clean()
	h.press("home", "enter")
	clean()
	h.press("esc")

	h.selectRow("harmless")
	h.press("d")
	clean()
	if runtime.GOOS != "windows" { // which refuses such a name
		if names := dirNames(t, dir); !slices.Equal(names, []string{"evil\x1b[2J"}) {
			t.Fatalf("folder holds %q", names)
		}
		h.press("d") // it exists now
		clean()
		h.press("n")
	}
	h.selectRow("..")
	h.press("d")
	if !h.m.statusErr || !strings.Contains(h.m.status, "can't be a file name") {
		t.Fatalf("status %q", h.m.status)
	}

	// The error of a system that refuses a name holds it as it is.
	h.c.responses[filesAPI] = []map[string]any{
		{"name": "refused", "path": "\x1b[2J\u202e" + strings.Repeat("x", 300), "type": "file", "size": 1},
	}
	h.press("r")
	h.selectRow("refused")
	h.press("d")
	if !h.m.statusErr {
		t.Fatalf("status %q", h.m.status)
	}
	clean()
}

func TestFilesErrors(t *testing.T) {
	h := newHarness(t, "member")
	h.withFiles(nil)
	h.c.responses[filesAPI] = apierr.Forbidden("forbidden", "you need write permission on the repository")
	h.press("r")
	h.wantView("you need write permission")
	delete(h.c.responses, filesAPI)
	h.press("r")
	h.wantView("can't show the files of a deployment yet", "update forge-pages")
}
