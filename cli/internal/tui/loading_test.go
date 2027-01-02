package tui

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// count is how often a request was made.
func (f *fakeClient) count(k string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == k {
			n++
		}
	}
	return n
}

// transport is a RoundTripper.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

// A project shows what its row in the list has at once, and its other tabs are loaded before someone opens them.
func TestProjectOpensAtOnce(t *testing.T) {
	h := newHarness(t, "admin")
	update := func(k tea.KeyMsg) tea.Cmd {
		_, cmd := h.m.Update(k)
		return cmd
	}
	load := update(tea.KeyMsg{Type: tea.KeyEnter})
	h.wantView("Overview", "fakeforge/acme/docs", "https://docs-acme.pages.test")
	if h.c.called("GET /api/v1/projects/docs-acme") {
		t.Fatal("the overview was loaded before its rows were shown")
	}
	h.exec(load)
	h.wantView("7") // the active deployment, which only the detail has here

	const previews = "GET /api/v1/projects/docs-acme/previews"
	if h.c.count("GET /api/v1/projects/docs-acme") != 1 || h.c.count(previews) != 1 {
		t.Fatalf("calls %v", h.c.calls)
	}
	again := update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	h.wantView("https://pr-4.docs-acme.pages.test")
	h.exec(again)
	if got := h.c.count(previews); got != 2 {
		t.Fatalf("previews loaded %d times: what was loaded ahead must be loaded again when it's shown", got)
	}
	// From then on a tab keeps what it shows until someone asks.
	h.press("1", "3")
	if got := h.c.count(previews); got != 2 {
		t.Fatalf("previews loaded %d times", got)
	}
}

// The account, the server and the first projects are asked for together.
func TestStartLoadsTogether(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/server"] = map[string]any{"base_domain": "pages.test"}
	h.c.calls = nil
	var arrived sync.WaitGroup
	arrived.Add(3)
	opts := Options{Client: api.New("https://pages.test", api.WithToken("session"), api.WithTransport(transport(func(r *http.Request) (*http.Response, error) {
		if slices.Contains([]string{"/api/v1/me", "/api/v1/server", "/api/v1/projects"}, r.URL.Path) && h.c.count("GET "+r.URL.Path) == 0 {
			arrived.Done()
			all := make(chan struct{})
			go func() { arrived.Wait(); close(all) }()
			select {
			case <-all:
			case <-time.After(5 * time.Second):
				t.Errorf("%s waited for an earlier request", r.URL.Path)
			}
		}
		return h.c.RoundTrip(r)
	})))}
	m, err := start(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	h.m = m
	h.m.width, h.m.height = 120, 30
	h.exec(h.m.load(h.m.current()))
	h.wantView("docs-acme", "spa-acme", "Invites")
	if got := h.c.count("GET /api/v1/projects"); got != 1 {
		t.Fatalf("%d project lists for the first screen", got)
	}
	h.press("r")
	if got := h.c.count("GET /api/v1/projects"); got != 2 {
		t.Fatalf("%d project lists after a refresh", got)
	}

	h.c.responses["GET /api/v1/me"] = apierr.Unauthorized("unauthenticated", "log in first")
	opts.Client = api.New("https://pages.test", api.WithToken("session"), api.WithTransport(h.c))
	if _, err := start(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "log in first") {
		t.Fatalf("start without a session: %v", err)
	}
}
