package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// fakeClient is an HTTP transport that answers API calls from a table of canned responses and
// records every call with its JSON body.
type fakeClient struct {
	mu        sync.Mutex
	responses map[string]any // "METHOD /path?query" → response body, func() any, or *apierr.Error
	calls     []string
	bodies    map[string]map[string]any
}

func (f *fakeClient) RoundTrip(req *http.Request) (*http.Response, error) {
	k := req.Method + " " + req.URL.RequestURI()
	f.mu.Lock()
	f.calls = append(f.calls, k)
	if req.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err == nil {
			f.bodies[k] = body
		}
	}
	resp, ok := f.responses[k]
	f.mu.Unlock()
	if !ok {
		resp = apierr.NotFound("not_found", "no fake response for %s", k)
	}
	if fn, ok := resp.(func() any); ok {
		resp = fn()
	}
	if rows, ok := resp.([]map[string]any); ok && req.URL.Path != "/api/v1/forges" {
		resp = apitypes.Page[map[string]any]{Items: rows, Page: 1, PageSize: 25, Total: len(rows)}
	}
	status := http.StatusOK
	if e, ok := resp.(*apierr.Error); ok {
		status, resp = e.Status, map[string]any{"error": e}
	}
	if resp == nil {
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{"Content-Type": {"application/json"}}, Request: req}, nil
}

func (f *fakeClient) body(k string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[k]
}

func (f *fakeClient) called(k string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == k {
			return true
		}
	}
	return false
}

type harness struct {
	t *testing.T
	m *model
	c *fakeClient
}

func newHarness(t *testing.T, role string) *harness {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	c := &fakeClient{bodies: map[string]map[string]any{}, responses: map[string]any{
		"GET /api/v1/projects": []map[string]any{
			{"name": "docs-acme", "forge": "fakeforge", "repo": "acme/docs", "production_branch": "main", "url": "https://docs-acme.pages.test", "previews": 1, "permission": "admin"},
			{"name": "spa-acme", "forge": "fakeforge", "repo": "globex/spa", "production_branch": "main", "url": "https://spa-acme.pages.test", "permission": "write", "namespace": "fakeforge/globex"},
		},
		"GET /api/v1/projects/docs-acme": map[string]any{
			"name": "docs-acme", "forge": "fakeforge", "repo": "acme/docs", "production_branch": "main", "url": "https://docs-acme.pages.test", "active_deployment": 7, "previews": 1, "permission": "admin", "created_at": now,
		},
		"GET /api/v1/projects/docs-acme/previews": []map[string]any{
			{"number": 4, "url": "https://pr-4.docs-acme.pages.test", "updated_at": now, "expires_at": now},
		},
		"DELETE /api/v1/projects/docs-acme/previews/4": nil,
		"GET /api/v1/projects/docs-acme/tokens":        []map[string]any{},
		"POST /api/v1/projects/docs-acme/tokens":       map[string]any{"id": 3, "repo": "fakeforge/acme/docs", "token": "fp_secret_value"},
		"PATCH /api/v1/projects/docs-acme":             map[string]any{"name": "docs-acme", "production_branch": "release"},
		"GET /api/v1/memberships?namespace=fakeforge%2Facme": []map[string]any{
			{"identity": "fakeforge/alice", "account_id": 1, "account_name": "alice", "status": "owner", "joined_at": now},
			{"identity": "fakeforge/dave", "account_id": 4, "account_name": "dave", "status": "not_owner", "joined_at": now},
		},
		"GET /api/v1/namespaces": []map[string]any{
			{"namespace": "fakeforge/acme", "kind": "org", "id": "100", "enabled_by": 1, "enabled_by_name": "alice", "enabled_at": now, "member_count": 2},
			{"namespace": "fakeforge/beta", "kind": "org", "id": "101", "enabled_at": now, "member_count": 0},
		},
		"POST /api/v1/namespaces":                                               map[string]any{"namespace": "fakeforge/beta", "kind": "org"},
		"DELETE /api/v1/namespaces/fakeforge%2Facme":                            map[string]any{"disabled": "fakeforge/acme", "deleted_projects": 0},
		"DELETE /api/v1/namespaces/fakeforge%2Facme?delete_projects=true":       map[string]any{"disabled": "fakeforge/acme", "deleted_projects": 2},
		"DELETE /api/v1/memberships/fakeforge%2Facme":                           map[string]any{"namespace": "fakeforge/acme", "members": 0, "orphaned": true},
		"DELETE /api/v1/memberships/fakeforge%2Facme?identity=fakeforge%2Fdave": map[string]any{"namespace": "fakeforge/acme", "members": 1},
		"GET /api/v1/invites": []map[string]any{
			{"id": 1, "role": "member", "status": "redeemed", "expires_at": now, "created_by": 1, "created_by_name": "alice", "redeemed_by": 2, "redeemed_by_name": "bob"},
			{"id": 2, "role": "member", "status": "redeemed", "expires_at": now, "created_by": 1, "created_by_name": "alice", "redeemed_by": 9},
		},
		"GET /api/v1/users": []map[string]any{
			{"id": 1, "name": "alice", "role": "admin", "identities": []map[string]any{{"forge": "fakeforge", "username": "alice"}}},
			{"id": 2, "name": "bob", "role": "member", "identities": []map[string]any{}},
		},
		"PATCH /api/v1/users/1": map[string]any{"id": 1, "name": "Alice A", "role": "admin"},
		"GET /api/v1/me": map[string]any{"account": map[string]any{"id": 1, "name": "alice", "role": role}, "identities": []map[string]any{
			{"id": 1, "forge": "fakeforge", "username": "alice", "user_id": "1", "logged_in": true},
			{"id": 2, "forge": "fakeforge", "username": "alice-work", "user_id": "7", "logged_in": false},
		}},
		"GET /api/v1/forges":             []map[string]any{{"host": "fakeforge", "type": "github", "login": true}},
		"DELETE /api/v1/me/identities/2": nil,
		"POST /api/v1/auth/device": map[string]any{
			"request_id": "req1", "mode": "device", "verification_uri": "https://fakeforge/device", "user_code": "ABCD-1234", "interval": 1, "expires_in": 60,
		},
	}}
	opts := Options{Client: api.New("https://pages.test", api.WithToken("session"), api.WithTransport(c)), Poll: func(int) time.Duration { return 0 }}
	var me apitypes.Me
	me.Account.Name, me.Account.Role = "alice", role
	var info apitypes.ServerInfo
	info.BaseDomain, info.ManagedTLS = "pages.test", true
	info.DefaultAccess.Production, info.DefaultAccess.Previews = "public", "private"
	h := &harness{t: t, m: newModel(context.Background(), opts, me, info), c: c}
	h.m.width, h.m.height = 120, 30
	h.exec(h.m.load(h.m.current()))
	return h
}

// exec runs a command like the Bubble Tea runtime would, feeding loads and action results back
// into the model. Timer-based commands (cursor blink, spinner) are dropped.
func (h *harness) exec(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(100 * time.Millisecond):
		return nil
	}
	switch msg := msg.(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			h.exec(c)
		}
	case loadedMsg, doneMsg, forgesLoadedMsg, openedMsg:
		_, next := h.m.Update(msg)
		h.exec(next)
	}
	return msg
}

func (h *harness) press(keys ...string) tea.Msg {
	var last tea.Msg
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "pgdown":
			msg = tea.KeyMsg{Type: tea.KeyPgDown}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "home":
			msg = tea.KeyMsg{Type: tea.KeyHome}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		_, cmd := h.m.Update(msg)
		last = h.exec(cmd)
	}
	return last
}

// input returns the open input dialog's field, after checking its initial value.
func (h *harness) input(initial string) *textinput.Model {
	h.t.Helper()
	d, ok := h.m.dialog.(*inputDialog)
	if !ok {
		h.t.Fatalf("dialog %T, want an input", h.m.dialog)
	}
	if d.input.Value() != initial {
		h.t.Fatalf("input starts with %q, want %q", d.input.Value(), initial)
	}
	return &d.input
}

// choose picks one of an open choice dialog's options, after checking the one it starts on.
func (h *harness) choose(initial, value string) {
	h.t.Helper()
	d, ok := h.m.dialog.(*choiceDialog)
	if !ok {
		h.t.Fatalf("dialog %T, want a choice", h.m.dialog)
	}
	if got := d.options[d.cursor].value; got != initial {
		h.t.Fatalf("choice starts on %q, want %q", got, initial)
	}
	for range d.options {
		if d.options[d.cursor].value == value {
			h.press("enter")
			return
		}
		h.press("down")
	}
	h.t.Fatalf("no option %q", value)
}

// toggle selects or deselects options of an open dialog that takes several.
func (h *harness) toggle(values ...string) {
	h.t.Helper()
	d, ok := h.m.dialog.(*choiceDialog)
	if !ok || !d.many {
		h.t.Fatalf("dialog %T, want a choice of many", h.m.dialog)
	}
	for _, v := range values {
		for d.options[d.cursor].value != v {
			h.press("down")
		}
		h.press(" ")
	}
}

func (h *harness) wantView(parts ...string) {
	h.t.Helper()
	v := h.m.View()
	for _, l := range strings.Split(v, "\n") {
		if w := lipgloss.Width(l); w > h.m.width {
			h.t.Fatalf("line is %d wide on a %d-column terminal: %q", w, h.m.width, l)
		}
	}
	for _, p := range parts {
		if !strings.Contains(v, p) {
			h.t.Fatalf("view lacks %q:\n%s", p, v)
		}
	}
}

func TestBrowseAndFilter(t *testing.T) {
	h := newHarness(t, "member")
	h.wantView("docs-acme", "spa-acme", "1 Projects", "2 Namespaces", "alice (member)")
	if strings.Contains(h.m.View(), "Invites") {
		t.Fatal("members don't get the admin tabs")
	}
	h.c.responses["GET /api/v1/projects?q=spa"] = h.c.responses["GET /api/v1/projects"].([]map[string]any)[1:]
	h.press("/", "s", "p", "a", "enter")
	if st := h.m.current(); len(st.shown) != 1 || st.shown[0].key != "spa-acme" {
		t.Fatalf("filter: %+v", st.shown)
	}
	h.press("esc")
	if len(h.m.current().shown) != 2 {
		t.Fatal("esc clears the filter")
	}
	h.press("2")
	h.wantView("fakeforge/acme", "org")

	if _, ok := h.press("q").(tea.QuitMsg); !ok {
		t.Fatal("q at the top quits")
	}
}

func TestAdminTabs(t *testing.T) {
	h := newHarness(t, "admin")
	h.wantView("3 Invites", "4 Users", "5 TLS", "6 Account")

	// Invites name their creator and redeemer.
	h.press("3")
	h.wantView("CREATED BY", "REDEEMED BY", "alice", "bob", "(removed)")
	// A new invite shows the CLI command, and the browser link when the server has a dashboard.
	h.c.responses["POST /api/v1/invites"] = map[string]any{
		"id": 9, "code": "inv-secret", "role": "member", "status": "open", "created_at": "2026-01-01T00:00:00Z", "expires_at": "2026-01-08T00:00:00Z",
		"browser_url": "https://pages.test/login#invite=inv-secret",
	}
	h.press("n")
	h.input("7d").SetValue("2w")
	h.press("enter")
	if b := h.c.body("POST /api/v1/invites"); b["expires"] != "2w" || b["admin"] == true {
		t.Fatalf("invite request %v", b)
	}
	h.wantView("--invite inv-secret", "join in a browser", "https://pages.test/login#invite=inv-secret")
	// Closing a secret takes two keys, so one meant for something else can't lose it.
	h.press("esc")
	h.wantView("--invite inv-secret", "Saved it?")
	h.press("x")
	h.wantView("--invite inv-secret", "enter to close")
	h.press("esc", "y")
	if h.m.dialog != nil {
		t.Fatalf("dialog %T after saving", h.m.dialog)
	}
	// Admin invites confirm first. A refused expiry asks again with what was typed.
	created := h.c.responses["POST /api/v1/invites"]
	h.c.responses["POST /api/v1/invites"] = apierr.BadRequest("invalid_expiry", "expires must be a duration like 7d")
	h.press("A")
	h.wantView("a server admin?")
	h.press("y")
	h.input("7d").SetValue("soon")
	h.press("enter")
	h.wantView("expires must be a duration like 7d")
	h.c.responses["POST /api/v1/invites"] = created
	h.input("soon").SetValue("12h")
	h.press("enter")
	if b := h.c.body("POST /api/v1/invites"); b["expires"] != "12h" || b["admin"] != true {
		t.Fatalf("admin invite request %v", b)
	}
	h.press("esc", "y")

	// Rename a user: the input starts with the current name.
	h.press("4")
	h.wantView("alice", "bob")
	h.press("e")
	h.input("alice").SetValue("Alice A")
	h.press("enter")
	if b := h.c.body("PATCH /api/v1/users/1"); b["name"] != "Alice A" || b["role"] != nil {
		t.Fatalf("patch body %+v", b)
	}
}

func TestNamespaceActions(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/me"].(map[string]any)["identities"] = []map[string]any{{"id": 1, "forge": "fakeforge", "username": "alice"}}
	h.press("2")
	h.wantView("fakeforge/acme", "ENABLED BY", "alice")

	// Enable: with one login forge, the input starts with its host.
	h.press("n")
	h.input("fakeforge/").SetValue("fakeforge/beta")
	h.press("enter")
	if b := h.c.body("POST /api/v1/namespaces"); b["namespace"] != "fakeforge/beta" {
		t.Fatalf("enable body %+v", b)
	}
	h.wantView("Enabled fakeforge/beta (org).")

	// Disable keeps the sites; D also deletes the projects, after a stronger warning.
	h.press("d")
	h.wantView("Disable fakeforge/acme?")
	h.press("y")
	h.wantView("Disabled fakeforge/acme. Its sites keep serving.")
	// Cascading deletion names the projects and needs the namespace typed.
	h.c.responses["GET /api/v1/namespace-impact?namespace=fakeforge%2Facme&page_size=100"] = []map[string]any{
		{"kind": "project", "name": "docs", "action": "disable_deployments_or_delete"},
	}
	h.press("D")
	h.wantView("DELETE all its projects?", "Projects: docs.", "Type fakeforge/acme to confirm")
	h.input("").SetValue("fakeforge/acm")
	h.press("enter")
	h.wantView("the name doesn't match: nothing was deleted")
	if h.c.called("DELETE /api/v1/namespaces/fakeforge%2Facme?delete_projects=true") {
		t.Fatal("deleted after a mistyped name")
	}
	h.press("D")
	h.input("").SetValue("fakeforge/acme")
	h.press("enter")
	if !h.c.called("DELETE /api/v1/namespaces/fakeforge%2Facme?delete_projects=true") {
		t.Fatalf("calls %v", h.c.calls)
	}
	h.wantView("Disabled fakeforge/acme and deleted its projects (2).")
}

func TestNamespaceIdentityChoice(t *testing.T) {
	h := newHarness(t, "member")
	me := h.c.responses["GET /api/v1/me"].(map[string]any)
	me["identities"] = []map[string]any{{"forge": "fakeforge", "username": "alice"}, {"forge": "fakeforge", "username": "alice-work"}, {"forge": "other", "username": "al"}}
	h.press("2", "n")
	h.input("fakeforge/").SetValue("fakeforge/beta")
	h.press("enter")
	h.wantView("Join fakeforge/beta with", "Every identity that owns it")
	if strings.Contains(h.m.View(), "other/al") {
		t.Fatal("offers an identity on another forge")
	}
	h.choose("all", "fakeforge/alice-work")
	if b := h.c.body("POST /api/v1/namespaces"); b["namespace"] != "fakeforge/beta" || b["identity"] != "fakeforge/alice-work" {
		t.Fatalf("enable body %+v", b)
	}

	// One identity on the forge: nothing to choose.
	me["identities"] = me["identities"].([]map[string]any)[1:]
	delete(h.c.bodies, "POST /api/v1/namespaces")
	h.press("n")
	h.input("fakeforge/").SetValue("fakeforge/beta")
	h.press("enter")
	if b := h.c.body("POST /api/v1/namespaces"); b["namespace"] != "fakeforge/beta" || b["identity"] != nil {
		t.Fatalf("enable body %+v", b)
	}
}

func TestTypedDeletions(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["DELETE /api/v1/projects/docs-acme"] = nil
	h.press("enter", "D")
	h.wantView("Delete project docs-acme", "Type docs-acme to confirm")
	h.input("").SetValue("docs")
	h.press("enter")
	if h.c.called("DELETE /api/v1/projects/docs-acme") {
		t.Fatal("deleted after a mistyped name")
	}
	h.press("D")
	h.input("").SetValue("docs-acme")
	h.press("enter")
	if !h.c.called("DELETE /api/v1/projects/docs-acme") {
		t.Fatalf("calls %v", h.c.calls)
	}
	h.wantView("Deleted docs-acme.", "1 Projects")

	// Account removal shows its impact first.
	h.c.responses["GET /api/v1/users/2/impact?page_size=100"] = []map[string]any{
		{"kind": "token", "name": "fakeforge/acme/docs #3", "action": "revoke"},
		{"kind": "namespace", "name": "fakeforge/bob", "action": "disable"},
		{"kind": "namespace", "name": "fakeforge/acme", "action": "orphan"},
	}
	h.c.responses["DELETE /api/v1/users/2"] = nil
	h.press("4", "j", "D")
	h.wantView("Remove bob (account 2)?", "Revokes 1 project token(s)", "Disables personal namespace(s) fakeforge/bob.", "fakeforge/acme without members", "Type bob to confirm")
	h.input("").SetValue("bob")
	h.press("enter")
	if !h.c.called("DELETE /api/v1/users/2") {
		t.Fatalf("calls %v", h.c.calls)
	}
	h.wantView("Removed bob.")
}

func TestNamespaceMembers(t *testing.T) {
	h := newHarness(t, "admin")
	h.wantView("⚠ fakeforge/globex/spa") // the warning comes first, so truncation keeps it
	h.press("2")
	h.wantView("MEMBERS", "2 members", "⚠ no members")

	h.press("x")
	h.wantView("Leave fakeforge/acme?")
	h.press("y")
	h.wantView("Left fakeforge/acme. It has no members left: it keeps deploying, but nobody here vouches for it")

	// Enter shows the members; admins can remove one.
	h.press("enter")
	h.wantView("IDENTITY", "fakeforge/dave", "⚠ no longer owner")
	h.press("j", "D")
	h.wantView("Remove fakeforge/dave from fakeforge/acme?")
	h.press("y")
	h.wantView("Removed fakeforge/dave from fakeforge/acme.")
}

func TestAccountTab(t *testing.T) {
	h := newHarness(t, "member")
	var opened []string
	h.m.opts.Open = func(u string) error { opened = append(opened, u); return errors.New("no browser") }
	h.press("3")
	h.wantView("3 Account", "alice-work", "none (log in with it again)")

	// Linking: with one login forge there's nothing to ask; the dialog shows the device code while
	// the login is pending.
	var during string
	polls := 0
	h.c.responses["POST /api/v1/auth/poll"] = func() any {
		polls++
		if polls == 1 {
			during = h.m.View()
			return map[string]any{"status": "pending"}
		}
		return map[string]any{"status": "done", "linked": true, "account": map[string]any{"name": "alice"}}
	}
	h.press("n")
	if b := h.c.body("POST /api/v1/auth/device"); b["forge"] != "fakeforge" {
		t.Fatalf("link body %+v", b)
	}
	if !strings.Contains(during, "Link a fakeforge identity") || !strings.Contains(during, "ABCD-1234") {
		t.Fatalf("wait dialog:\n%s", during)
	}
	if len(opened) != 1 || opened[0] != "https://fakeforge/device" {
		t.Fatalf("opened %v", opened)
	}
	h.wantView("Linked the identity to alice.")
	if h.m.dialog != nil {
		t.Fatalf("dialog %T after linking", h.m.dialog)
	}

	// Unlinking asks first.
	h.press("j", "d")
	h.wantView("Unlink fakeforge/alice-work from your account?")
	h.press("y")
	if !h.c.called("DELETE /api/v1/me/identities/2") {
		t.Fatalf("calls %v", h.c.calls)
	}
}

func TestProjectActions(t *testing.T) {
	h := newHarness(t, "member")
	h.press("enter")
	h.wantView("forge-pages › docs-acme", "Overview", "Production branch", "main", "Active deployment", "7")

	// Change the production branch: the input starts with the current value.
	h.press("b")
	h.input("main").SetValue("release")
	h.press("enter")
	if b := h.c.body("PATCH /api/v1/projects/docs-acme"); b["production_branch"] != "release" {
		t.Fatalf("patch body %+v", b)
	}

	// Delete a preview after confirming.
	h.press("3")
	h.wantView("pr-4", "https://pr-4.docs-acme.pages.test")
	h.press("d")
	h.wantView("Delete preview pr-4 of docs-acme?")
	h.press("y")
	if !h.c.called("DELETE /api/v1/projects/docs-acme/previews/4") {
		t.Fatalf("calls %v", h.c.calls)
	}
	h.wantView("Deleted preview pr-4.")

	// A new token asks for scopes, a PR and a description, and is revealed once. "4n" typed quickly
	// arrives as one message.
	h.press("4n")
	h.wantView("What may the token do?", "[x] preview:deploy", "[ ] preview:read", "View protected previews")
	h.toggle("preview:read")
	h.press("enter")
	h.input("").SetValue("pr-4")
	h.press("enter")
	h.input("365d").SetValue("90d")
	h.press("enter")
	h.input("").SetValue("ci")
	h.press("enter")
	h.wantView("fp_secret_value", "shown only once")
	b := h.c.body("POST /api/v1/projects/docs-acme/tokens")
	if b["description"] != "ci" || b["expires"] != "90d" || b["preview"] != float64(4) || b["allow_production"] != nil {
		t.Fatalf("token body %+v", b)
	}
	if scopes, _ := b["scopes"].([]any); len(scopes) != 2 || scopes[0] != "preview:read" || scopes[1] != "preview:deploy" {
		t.Fatalf("token scopes %+v", b["scopes"])
	}
	h.press("enter", "y")

	// Errors land in the status line; the domain tab has no fake response.
	h.press("5")
	h.wantView("no fake response")

	// esc goes back to the project list.
	h.press("esc")
	h.wantView("1 Projects", "spa-acme")
}

func TestDomainsTab(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = map[string]any{"project": "docs-acme", "server_addresses": []string{"203.0.113.10", "2001:db8::1"}, "domains": []map[string]any{
		{"domain": "docs.tool.com", "primary": true, "verified": true, "checked_at": "2026-01-02T03:04:05Z", "cname_target": "docs-acme.pages.test", "txt_record": "_forge-pages.docs.tool.com", "txt_value": "v1"},
		{
			"domain": "www.docs.tool.com", "verified": false, "checked_at": "2026-01-02T03:04:05Z", "last_error": "www.docs.tool.com has no A/AAAA records",
			"needs_routing": true, "cname_target": "docs-acme.pages.test", "txt_record": "_forge-pages.www.docs.tool.com", "txt_value": "v2",
		},
		{
			"domain": "docs.dev", "verified": false, "needs_txt": true, "needs_routing": true,
			"cname_target": "docs-acme.pages.test", "txt_record": "_forge-pages.docs.dev", "txt_value": "v3",
		},
	}}
	h.c.responses["POST /api/v1/projects/docs-acme/domain/recheck"] = map[string]any{"project": "docs-acme", "domains": []map[string]any{
		{"domain": "www.docs.tool.com", "verified": true},
	}}
	h.press("enter", "5")
	h.wantView("DOMAIN", "docs.tool.com", "primary, verified · last checked", "www.docs.tool.com", "not verified · last checked",
		"www.docs.tool.com → docs-acme.pages.test", "or A", "www.docs.tool.com → 203.0.113.10", "and AAAA", "www.docs.tool.com → 2001:db8::1", "www.docs.tool.com has no A/AAAA records",
		"docs.dev", "not verified · not checked yet", `_forge-pages.docs.dev = "v3"`, "docs.dev → docs-acme.pages.test")
	// www's TXT record is in place, so it isn't asked for.
	if v := h.m.View(); strings.Contains(v, "_forge-pages.www.docs.tool.com") {
		t.Fatalf("asks for a TXT record that is in place:\n%s", v)
	}

	// c rechecks the domain the selected row belongs to, here from its TXT row.
	h.press("j", "j", "c")
	if b := h.c.body("POST /api/v1/projects/docs-acme/domain/recheck"); b["domain"] != "www.docs.tool.com" {
		t.Fatalf("recheck body %+v", b)
	}
	h.wantView("www.docs.tool.com verified.")
}

func TestDomainsTabWithoutServerAddresses(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = map[string]any{"project": "docs-acme", "domains": []map[string]any{
		{"domain": "docs.dev", "needs_routing": true, "cname_target": "docs-acme.pages.test"},
	}}
	h.press("enter", "5")
	h.wantView("or A/AAAA", "docs.dev → this server")
}

func TestDomainsTabEmpty(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = map[string]any{"project": "docs-acme", "domains": []map[string]any{}}
	h.press("enter", "5")
	h.wantView("No custom domain. Set `domains:` in forge-pages.yml and deploy production.")
}

func TestDomainsTabFailingRecheck(t *testing.T) {
	h := newHarness(t, "member")
	st := map[string]any{"project": "docs-acme", "domains": []map[string]any{{
		"domain": "docs.dev", "verified": true, "failing_since": "2026-01-02T03:04:05Z",
		"last_error": "missing TXT", "needs_txt": true, "txt_record": "_forge-pages.docs.dev", "txt_value": "v3",
	}}}
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = st
	h.c.responses["POST /api/v1/projects/docs-acme/domain/recheck"] = st
	h.press("enter", "5")
	h.wantView("active but DNS check failed", "missing TXT", `_forge-pages.docs.dev = "v3"`)
	h.press("c")
	h.wantView("docs.dev active but DNS check failed.")
}

// tlsInventory is an instance with a failed, a renewal-troubled and a ready certificate, in the
// server's default order: those needing attention first.
func tlsInventory() map[string]any {
	return map[string]any{"page": 1, "page_size": 25, "total": 3, "items": []map[string]any{
		{
			"hostname": "*.docs-acme.pages.test", "state": "failed", "next_attempt": "2026-01-02T04:00:00Z", "kind": "previews", "project": "docs-acme",
			"last_error": "The DNS provider rejected the request because API access is turned off for this zone; enable it and retry",
		},
		{"hostname": "pages.test", "state": "ready", "expires_at": "2026-01-09T12:00:00Z", "renewal_error": "rate limited"},
		{"hostname": "*.pages.test", "state": "ready", "expires_at": "2026-03-01T12:00:00Z"},
	}}
}

func TestTLSTab(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/tls"] = tlsInventory()
	h.press("5")
	h.wantView("HOSTNAME", "NEXT ATTEMPT", "*.docs-acme.pages.test", "failed", "*.pages.test", "ready", "⚠ renewal failing: rate limited", "r retry TLS")
	if st := h.m.current(); st.shown[0].key != "*.docs-acme.pages.test" || st.shown[1].key != "pages.test" {
		t.Fatalf("certificates are shown in the server's order: %+v", st.shown)
	}

	// Details show the whole error.
	h.c.responses["GET /api/v1/tls?hostname=%2A.docs-acme.pages.test&page_size=100"] = tlsInventory()
	h.press("enter")
	h.wantView("Certificate", "Hostname", "Project", "docs-acme", "Next attempt", "TLS error", "The DNS provider rejected", "enable it and retry")
	h.press("esc")

	// r retries the selected name and reloads; the cursor stays on it although it moved.
	inv := tlsInventory()
	h.c.responses["POST /api/v1/tls/retry"] = func() any {
		items := inv["items"].([]map[string]any)
		inv["items"] = []map[string]any{items[1], {"hostname": "*.docs-acme.pages.test", "state": "ready", "expires_at": "2026-04-01T12:00:00Z"}, items[2]}
		h.c.responses["GET /api/v1/tls"] = inv
		return map[string]any{"hostname": "*.docs-acme.pages.test", "state": "pending"}
	}
	h.press("r")
	if b := h.c.body("POST /api/v1/tls/retry"); b["hostname"] != "*.docs-acme.pages.test" {
		t.Fatalf("retry body %+v", b)
	}
	h.wantView("Retrying *.docs-acme.pages.test: provisioning.")
	if r, _ := h.m.current().selected(); r.key != "*.docs-acme.pages.test" || r.cells[1] != "ready" || h.m.current().table.Cursor() != 1 {
		t.Fatalf("after the retry: cursor %d on %+v", h.m.current().table.Cursor(), r)
	}

	// ctrl+r still refreshes, and the help says so.
	before := len(h.c.calls)
	_, cmd := h.m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	h.exec(cmd)
	if got := h.c.calls[before:]; len(got) != 1 || got[0] != "GET /api/v1/tls" {
		t.Fatalf("ctrl+r called %v", got)
	}
	h.press("?")
	h.wantView("ctrl+r", "refresh", "retry TLS")
	h.press("esc")

	// After a failed load, r loads again instead of retrying a certificate.
	h.c.responses["GET /api/v1/tls"] = apierr.BadGateway("x", "server is restarting")
	_, cmd = h.m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	h.exec(cmd)
	h.wantView("server is restarting", "r to retry")
	h.c.responses["GET /api/v1/tls"] = map[string]any{"page": 1, "page_size": 25, "total": 0, "items": []any{}}
	h.press("r")
	h.wantView("This server manages no certificates.")
}

func TestDomainsTabTLS(t *testing.T) {
	st := map[string]any{"project": "docs-acme", "domains": []map[string]any{
		{
			"domain": "docs.tool.com", "primary": true, "verified": true,
			"tls": map[string]any{"hostname": "docs.tool.com", "state": "failed", "last_error": "port 80 is unreachable"},
		},
		{
			"domain": "docs.dev", "needs_txt": true, "txt_record": "_forge-pages.docs.dev", "txt_value": "v3",
			"tls": map[string]any{"hostname": "docs.dev", "state": "not_requested"},
		},
	}}
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = st
	h.c.responses["POST /api/v1/tls/retry"] = map[string]any{"hostname": "docs.tool.com", "state": "pending"}
	h.press("enter", "5")
	h.wantView("primary, verified", "TLS", "failed: port 80 is unreachable", "not requested (waits for DNS verification)", "r retry TLS")

	h.press("r")
	if b := h.c.body("POST /api/v1/tls/retry"); b["hostname"] != "docs.tool.com" {
		t.Fatalf("retry body %+v", b)
	}
	h.wantView("Retrying docs.tool.com: provisioning.")

	// Details show DNS and TLS apart; the actions work there too.
	h.press("enter")
	h.wantView("docs-acme › docs.tool.com", "DNS checked", "TLS error", "port 80 is unreachable", "c check DNS now", "r retry TLS")
	h.press("esc")

	// An unverified domain has no certificate to retry.
	calls := len(h.c.calls)
	h.press("j", "j", "r")
	if slices.Contains(h.c.calls[calls:], "POST /api/v1/tls/retry") {
		t.Fatalf("calls %v", h.c.calls[calls:])
	}
	h.wantView("docs.dev gets a certificate once its DNS is verified")

	// Members see the status, and r refreshes.
	h = newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme/domain"] = st
	h.press("enter", "5")
	h.wantView("failed: port 80 is unreachable")
	if strings.Contains(h.m.View(), "retry TLS") {
		t.Fatal("members can't retry")
	}
	h.press("r")
	if h.c.called("POST /api/v1/tls/retry") {
		t.Fatal("a member's r retried a certificate")
	}
}

func TestOverviewTLS(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme"] = map[string]any{
		"name": "docs-acme", "forge": "fakeforge", "repo": "acme/docs", "production_branch": "main", "permission": "read",
		"production_tls": map[string]any{"hostname": "*.pages.test", "state": "ready", "expires_at": "2026-03-01T12:00:00Z"},
		"preview_tls":    map[string]any{"hostname": "*.docs-acme.pages.test", "state": "not_requested"},
	}
	h.press("enter")
	h.wantView("Production TLS", "ready, expires 2026-03-01", "Preview TLS", "not requested (provisioned with the first preview)")
}

func TestOverviewCustomDomains(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects/docs-acme"] = map[string]any{
		"name": "docs-acme",
		"domains": []map[string]any{
			{"domain": "a.dev", "primary": true, "verified": true},
			{"domain": "b.dev"},
		},
	}
	h.press("enter")
	h.wantView("Custom domains", "a.dev (primary, verified)", "b.dev (not verified)")
	lines := strings.Split(h.m.View(), "\n")
	for i, line := range lines {
		if strings.Contains(line, "Custom domains") && strings.Contains(line, "a.dev") &&
			i+1 < len(lines) && strings.Contains(lines[i+1], "b.dev") {
			return
		}
	}
	t.Fatalf("expected consecutive custom domain rows:\n%s", h.m.View())
}

func TestOverviewKeepsSelectedDomainOnRefresh(t *testing.T) {
	h := newHarness(t, "member")
	domains := []map[string]any{{"domain": "a.dev"}, {"domain": "b.dev"}, {"domain": "c.dev"}}
	h.c.responses["GET /api/v1/projects/docs-acme"] = map[string]any{"name": "docs-acme", "domains": domains}
	h.press("enter")
	s := h.m.current()
	for i, r := range s.shown {
		if strings.HasPrefix(r.cells[1], "b.dev ") {
			s.table.SetCursor(i)
			break
		}
	}
	domains[1], domains[2] = domains[2], domains[1]
	domains[2]["verified"] = true
	h.press("r")
	if r, ok := h.m.current().selected(); !ok || r.cells[0] != "" || r.cells[1] != "b.dev (verified)" {
		t.Fatalf("expected selection to follow b.dev, got %v", r.cells)
	}
}

func TestTokenScopes(t *testing.T) {
	h := newHarness(t, "member")
	h.press("enter", "4")

	// Production scopes skip the PR question and confirm first.
	h.press("n")
	h.toggle("production:deploy")
	h.press("enter")
	h.input("365d")
	h.press("enter")
	h.input("").SetValue("release")
	h.press("enter")
	h.wantView("Create a token that can deploy production?")
	h.press("y")
	h.wantView("fp_secret_value")
	if b := h.c.body("POST /api/v1/projects/docs-acme/tokens"); b["preview"] != nil || len(b["scopes"].([]any)) != 2 {
		t.Fatalf("token body %+v", b)
	}
	h.press("enter", "y")

	// Without a scope there's nothing to continue with.
	delete(h.c.bodies, "POST /api/v1/projects/docs-acme/tokens")
	h.press("n")
	h.toggle("preview:deploy")
	h.press("enter")
	h.wantView("What may the token do?")
	h.press("esc")

	// PR 0 must not turn into the server's broader default.
	for _, pr := range []string{"0", "pr-0", "-3"} {
		h.press("n", "enter")
		h.input("").SetValue(pr)
		h.press("enter")
		h.wantView("must be positive")
		if h.c.body("POST /api/v1/projects/docs-acme/tokens") != nil {
			t.Fatalf("PR %s reached the server", pr)
		}
		h.input(pr) // asks again with what was typed
		h.press("esc")
	}

	// An expiry the server refuses is asked for again; the rest is kept.
	h.c.responses["POST /api/v1/projects/docs-acme/tokens"] = apierr.BadRequest("invalid_expiry", "expires must be a duration like 90d")
	h.press("n", "enter", "enter")
	h.input("365d").SetValue("soon")
	h.press("enter")
	h.input("").SetValue("ci")
	h.press("enter")
	h.wantView("expires must be a duration like 90d")
	h.input("soon").SetValue("30d")
	h.press("enter")
	h.input("ci")
}

func TestAccess(t *testing.T) {
	h := newHarness(t, "member")
	access := func(configured, effective, source string) map[string]any {
		return map[string]any{"configured": configured, "effective": effective, "source": source}
	}
	project := h.c.responses["GET /api/v1/projects/docs-acme"].(map[string]any)
	project["production_access"] = map[string]any{
		"configured": "public", "effective": "public", "source": "project",
		"warnings": []string{"production is public, but fakeforge/acme/docs is private"},
	}
	project["preview_access"] = access("inherit", "public", "server")
	h.c.responses["GET /api/v1/projects/docs-acme/access"] = map[string]any{
		"project": "docs-acme", "repo_private": true, "override_count": 1,
		"production": access("private", "private", "project"), "previews": access("inherit", "private", "server"),
	}
	h.c.responses["GET /api/v1/projects/docs-acme/previews?page_size=100"] = []map[string]any{{"number": 4}}
	h.c.responses["GET /api/v1/projects/docs-acme/previews/4/access"] = map[string]any{"number": 4, "configured": "inherit", "effective": "private", "source": "project"}
	h.c.responses["GET /api/v1/projects/docs-acme/previews/9/access"] = map[string]any{"number": 9, "configured": "inherit", "effective": "private", "source": "project"}
	h.c.responses["GET /api/v1/projects/docs-acme/previews"] = []map[string]any{
		{"number": 4, "url": "https://pr-4.docs-acme.pages.test", "access": access("inherit", "private", "project")},
	}
	h.c.responses["PUT /api/v1/projects/docs-acme/access/previews"] = map[string]any{"access": access("private", "private", "project")}
	h.c.responses["PUT /api/v1/projects/docs-acme/access/production"] = map[string]any{
		"access": access("password", "password", "project"), "generated_password": "maple-orbit-sunny",
	}
	h.c.responses["PUT /api/v1/projects/docs-acme/previews/4/access"] = map[string]any{"access": access("password", "password", "preview")}
	h.c.responses["PUT /api/v1/projects/docs-acme/previews/9/access"] = map[string]any{
		"access": map[string]any{"configured": "public", "effective": "public", "source": "preview", "pending": true},
	}

	h.press("enter")
	h.wantView("Production access", "public, set here", "Preview access", "public, inherited from the server default",
		"production is public, but fakeforge/acme/docs is private")

	// v: the preview default, starting from the configured mode. Nothing changes before the confirmation.
	h.press("v")
	h.wantView("Access for Previews of docs-acme", "Anyone can view it")
	h.choose("inherit", "public")
	h.wantView("private → public", "Its repository is private: this publishes the built site.", "Previews with their own access keep it (1).")
	h.press("n")
	if h.c.body("PUT /api/v1/projects/docs-acme/access/previews") != nil {
		t.Fatal("changed access without a confirmation")
	}
	h.press("v")
	h.choose("inherit", "private")
	h.press("y")
	if b := h.c.body("PUT /api/v1/projects/docs-acme/access/previews"); b["mode"] != "private" || b["password"] != nil {
		t.Fatalf("preview default body %+v", b)
	}

	// The configured mode again changes nothing.
	h.press("a")
	h.choose("private", "private")
	h.wantView("Unchanged.")

	// a: production to password with a generated password, revealed once.
	h.press("a")
	h.choose("private", "password")
	d := h.input("")
	if d.EchoMode != textinput.EchoPassword {
		t.Fatal("the password input echoes")
	}
	h.press("enter")
	h.wantView("private → password", "Anyone who knows the password.")
	h.press("y")
	h.wantView("maple-orbit-sunny", "shown only once")
	if b := h.c.body("PUT /api/v1/projects/docs-acme/access/production"); b["mode"] != "password" || b["generate_password"] != true {
		t.Fatalf("production body %+v", b)
	}
	h.press("enter", "y")

	// Inherit names what it resolves to, and warns when that is public.
	h.press("a")
	h.wantView("Follows the default, now public")
	h.choose("private", "inherit")
	h.wantView("private → inherit public", "this publishes the built site")
	h.press("n")

	// Previews show their access; a sets the selected one's password, asked twice.
	h.press("3")
	h.wantView("ACCESS", "private (project)")
	h.press("a")
	h.choose("inherit", "password")
	h.input("").SetValue("correct horse")
	h.press("enter")
	h.input("").SetValue("correct horse")
	h.press("enter", "y")
	if b := h.c.body("PUT /api/v1/projects/docs-acme/previews/4/access"); b["mode"] != "password" || b["password"] != "correct horse" {
		t.Fatalf("preview body %+v", b)
	}
	if v := h.m.View(); strings.Contains(v, "correct horse") {
		t.Fatalf("the password is shown:\n%s", v)
	}

	// A password that is too short or doesn't match is asked for again, and nothing changes.
	delete(h.c.bodies, "PUT /api/v1/projects/docs-acme/previews/4/access")
	h.press("a")
	h.choose("inherit", "password")
	h.input("").SetValue("short")
	h.press("enter")
	h.wantView("at least 8 characters", "Password for pr-4 of docs-acme")
	h.input("").SetValue("correct horse")
	h.press("enter")
	h.input("").SetValue("correct house")
	h.press("enter")
	h.wantView("The passwords don't match.", "Password for pr-4 of docs-acme")
	h.press("esc")
	if h.c.body("PUT /api/v1/projects/docs-acme/previews/4/access") != nil {
		t.Fatal("a mismatched password was sent")
	}

	// A: any PR number, also before its first deploy.
	h.press("A")
	h.input("").SetValue("x9")
	h.press("enter")
	h.wantView("is not a pull/merge request number")
	h.input("x9").SetValue("9")
	h.press("enter")
	h.choose("inherit", "public")
	h.press("y")
	h.wantView("pr-9 of docs-acme: public, set here; pending until the first deploy")
	if b := h.c.body("PUT /api/v1/projects/docs-acme/previews/9/access"); b["mode"] != "public" {
		t.Fatalf("pr-9 body %+v", b)
	}
}

func TestPageNavigation(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects"] = apitypes.Page[apitypes.Project]{Page: 1, PageSize: 25, Total: 26, Items: []apitypes.Project{{Name: "first"}}}
	h.c.responses["GET /api/v1/projects?page=2"] = apitypes.Page[apitypes.Project]{Page: 2, PageSize: 25, Total: 26, Items: []apitypes.Project{{Name: "last"}}}
	h.press("r", "]")
	h.wantView("last", "26–26 of 26")
	h.press("[")
	h.wantView("first", "1–25 of 26")
	h.press("]")
	h.c.responses["GET /api/v1/projects?page=2"] = apitypes.Page[apitypes.Project]{Page: 2, PageSize: 25, Total: 25, Items: []apitypes.Project{}}
	h.press("r")
	h.wantView("first")

	// A page that fails to load leaves the position where it was, so ] tries the same page again.
	h.c.responses["GET /api/v1/projects"] = apitypes.Page[apitypes.Project]{Page: 1, PageSize: 25, Total: 26, Items: []apitypes.Project{{Name: "first"}}}
	h.c.responses["GET /api/v1/projects?page=2"] = apierr.BadGateway("forge_error", "the forge is down")
	h.press("r", "]")
	h.wantView("the forge is down")
	if st := h.m.current(); st.page != 1 {
		t.Fatalf("page %d after a failed load", st.page)
	}
	h.c.responses["GET /api/v1/projects?page=2"] = apitypes.Page[apitypes.Project]{Page: 2, PageSize: 25, Total: 26, Items: []apitypes.Project{{Name: "last"}}}
	h.press("]")
	h.wantView("last", "26–26 of 26")
}

func TestSessionControlsAndRegistration(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/me/sessions"] = []map[string]any{{"id": "current", "client": "forge-pages CLI v0.6.0", "current": true}, {"id": "other", "client": "Chrome 143 on desktop"}}
	h.c.responses["DELETE /api/v1/me/sessions?except_current=true"] = nil
	h.press("7")
	h.wantView("forge-pages CLI v0.6.0 (this session)")
	h.press("j", "d")
	h.wantView("Revoke Chrome 143 on desktop, signed in")
	h.press("n", "D")
	h.wantView("Revoke every session")
	h.press("y")
	if !h.c.called("DELETE /api/v1/me/sessions?except_current=true") {
		t.Fatal("did not revoke other sessions")
	}
	h.c.responses["GET /api/v1/repositories"] = []map[string]any{{"repo": "fakeforge/acme/site", "eligible": true}}
	h.c.responses["POST /api/v1/projects"] = apierr.Conflict("name_taken", "name unavailable")
	h.press("8", "n")
	h.input("fakeforge/acme/site")
	h.input("fakeforge/acme/site").SetValue("site")
	h.press("enter")
	h.wantView("Enter it as <forge host>/<owner>/<repo>")
	h.input("site").SetValue("https://fakeforge/acme/site.git")
	h.press("enter", "enter", "enter")
	h.choose("inherit", "password")
	h.press("enter")
	h.choose("inherit", "password")
	h.press("enter")
	h.wantView("site.pages.test")
	if strings.Contains(h.m.View(), "Anyone can read") {
		t.Fatal("warns about public access to protected environments")
	}
	h.press("y")
	h.wantView("name unavailable")
	h.input("site-acme")
	// Any other refusal starts over with everything that was entered.
	h.c.responses["POST /api/v1/projects"] = apierr.Forbidden("namespace_not_enabled", "fakeforge/acme isn't enabled")
	h.press("enter", "y")
	h.wantView("fakeforge/acme isn't enabled")
	h.input("fakeforge/acme/site")
	h.press("enter")
	h.input("site-acme")
	h.press("enter")
	h.input("main").SetValue("bad..branch")
	h.press("enter")
	h.choose("password", "password")
	h.press("enter")
	h.choose("password", "password")
	h.press("enter")
	h.c.responses["POST /api/v1/projects"] = apierr.BadRequest("invalid_branch", "not a valid branch name")
	h.press("y")
	h.wantView("not a valid branch name")
	h.input("bad..branch").SetValue("main")
	h.c.responses["POST /api/v1/projects"] = map[string]any{"name": "site-acme", "production_password": "one", "preview_password": "two"}
	h.press("enter")
	h.wantView("site-acme.pages.test")
	h.press("y")
	h.wantView("Production: one", "Previews: two", "forge-pages/action@v0", "server: https://pages.test")
	body := h.c.body("POST /api/v1/projects")
	if body["name"] != "site-acme" || body["production_branch"] != "main" || body["repo"] != "fakeforge/acme/site" {
		t.Fatalf("registration %+v", body)
	}
	for _, field := range []string{"production_access", "preview_access"} {
		if body[field].(map[string]any)["generate_password"] != true {
			t.Fatalf("missing %s", field)
		}
	}
}

// The suggested names are the server's, and public access is pointed out before and after, also when it is
// only the server default.
func TestRegistrationNamesAndWarnings(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/repositories"] = []map[string]any{{"repo": "gitlab.com/Acme/Web_Team/My.Docs", "eligible": true}}
	h.c.responses["POST /api/v1/projects"] = apierr.Conflict("name_taken", "name unavailable")
	h.press("8", "n", "enter", "enter", "enter")
	h.choose("inherit", "inherit") // production is public by default
	h.choose("inherit", "private")
	h.wantView("my-docs.pages.test", "public (server default)", "Anyone can read what is public")
	h.press("y")
	h.input("my-docs-web-team-acme")
	h.c.responses["POST /api/v1/projects"] = map[string]any{"name": "my-docs-web-team-acme", "production_access": map[string]any{
		"effective": "public", "warnings": []string{"production is public, but the repository is private"},
	}}
	h.press("enter", "y")
	h.wantView("Set up CI", "production is public, but the repository is private")
	h.press("enter")
	h.wantView("Registered my-docs-web-team-acme.")
}

// After a failed reload the rows are hidden, so nothing may act on the one that was selected.
func TestFailedReloadHidesRowsFromActions(t *testing.T) {
	h := newHarness(t, "admin")
	h.press("2", "j")
	namespaces := h.c.responses["GET /api/v1/namespaces"]
	h.c.responses["GET /api/v1/namespaces"] = apierr.Forbidden("forbidden", "unavailable")
	h.press("r")
	h.wantView("unavailable")
	h.press("d")
	if h.m.dialog != nil {
		t.Fatalf("acts on a hidden row:\n%s", h.m.View())
	}
	h.c.responses["GET /api/v1/namespaces"] = namespaces
	h.press("r", "d")
	h.wantView("Disable fakeforge/beta?")
}

// A question about a large impact asks for one page of it and counts the rest.
func TestImpactQuestionsAreBounded(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/namespace-impact?namespace=fakeforge%2Facme&page_size=100"] = apitypes.Page[map[string]any]{
		Page: 1, PageSize: 100, Total: 130, Items: []map[string]any{{"kind": "project", "name": "docs"}},
	}
	h.press("2", "D")
	h.wantView("Projects: docs and 129 more.")
	h.press("esc")
	h.c.responses["GET /api/v1/users/2/impact?page_size=100"] = apitypes.Page[map[string]any]{
		Page: 1, PageSize: 100, Total: 130, Items: []map[string]any{{"kind": "token", "name": "fakeforge/acme/docs #3"}},
	}
	h.press("4", "j", "D")
	h.wantView("Revokes 1 project token(s)", "and 129 more")
}

func TestRollbackComparesDeployments(t *testing.T) {
	h := newHarness(t, "member")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	live := map[string]any{"id": 7, "environment": "production", "status": "active", "commit_sha": "aaaaaaaaaaaaaaaa", "files": 3, "created_at": now}
	h.c.responses["GET /api/v1/projects/docs-acme/deployments"] = []map[string]any{
		live, {"id": 5, "environment": "production", "status": "superseded", "commit_sha": "bbbbbbbbbbbbbbbb", "files": 2, "created_at": now},
	}
	h.c.responses["GET /api/v1/projects/docs-acme/deployments/7"] = live
	h.c.responses["POST /api/v1/projects/docs-acme/rollback"] = map[string]any{"project": "docs-acme", "deployment": map[string]any{"id": 5}}
	h.press("enter", "2")
	h.wantView("superseded")
	h.press("R")
	h.wantView("production already serves deployment 7")
	h.press("j", "R")
	h.wantView("Serve deployment 5 as production of docs-acme?", "Active:    7, commit aaaaaaaaaaaa, 3 files", "Selected:  5, commit bbbbbbbbbbbb, 2 files")
	h.press("y")
	if b := h.c.body("POST /api/v1/projects/docs-acme/rollback"); b["deployment_id"] != float64(5) {
		t.Fatalf("rollback body %+v", b)
	}
	h.wantView("Production of docs-acme now serves deployment 5.")
}

// withBrowser records the URLs that the TUI opens; fail makes the browser fail to start.
func (h *harness) withBrowser(fail error) *[]string {
	opened := &[]string{}
	h.m.opts.Open = func(u string) error { *opened = append(*opened, u); return fail }
	return opened
}

const repoURL = "https://fakeforge/acme/docs"

// withDeployments adds a deployment by CI, a preview's, one by project token and one from before the server
// recorded the CI run.
func (h *harness) withDeployments() {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ds := []map[string]any{
		{
			"id": 9, "environment": "production", "status": "active", "commit_sha": "aaaaaaaaaaaaaaaaaaaaaaaa", "ref": "refs/heads/feature/login",
			"files": 3, "bytes": 2048, "created_at": now, "created_by": "oidc:repo:acme/docs:ref:refs/heads/feature/login",
			"ci": map[string]any{
				"issuer": "https://token.fakeforge", "subject": "repo:acme/docs:ref:refs/heads/feature/login", "event": "push",
				"run_id": "555", "run_number": "128", "workflow": "Pages", "actor": "alice",
			},
			"links": map[string]any{
				"commit": repoURL + "/commit/aaaa", "ref": repoURL + "/tree/feature/login", "run": repoURL + "/actions/runs/555",
				"workflow": repoURL + "/actions/workflows/pages.yml", "actor": "https://fakeforge/alice",
			},
		},
		{
			"id": 8, "environment": "pr-42", "status": "active", "commit_sha": "bbbbbbbb", "ref": "refs/pull/42/merge", "created_at": now, "created_by": "oidc:old",
			"links": map[string]any{"commit": repoURL + "/commit/bbbb", "pull_request": repoURL + "/pull/42", "ref": repoURL + "/pull/42"},
		},
		{"id": 7, "environment": "production", "status": "inactive", "commit_sha": "../evil", "ref": "main", "created_at": now, "created_by": "token:5"},
	}
	h.c.responses["GET /api/v1/projects/docs-acme/deployments"] = ds
	for _, d := range ds {
		h.c.responses[fmt.Sprintf("GET /api/v1/projects/docs-acme/deployments/%d", d["id"])] = d
	}
}

// selectRow moves the cursor to the row whose first cell is name.
func (h *harness) selectRow(name string) {
	h.t.Helper()
	st := h.m.current()
	i := slices.IndexFunc(st.shown, func(r row) bool { return r.cells[0] == name })
	if i < 0 {
		h.t.Fatalf("no row %q", name)
	}
	st.table.SetCursor(i)
}

// wantOpened checks which page a key opened last.
func (h *harness) wantOpened(opened *[]string, want string) {
	h.t.Helper()
	if n := len(*opened); n == 0 || (*opened)[n-1] != want {
		h.t.Fatalf("opened %v, want %s", *opened, want)
	}
	if h.m.status != "Opened "+want {
		h.t.Fatalf("status %q", h.m.status)
	}
}

func TestLinks(t *testing.T) {
	h := newHarness(t, "admin")
	opened := h.withBrowser(nil)
	projectLinks := map[string]any{"repository": repoURL, "namespace": "https://fakeforge/acme", "production_branch": repoURL + "/tree/main"}
	h.c.responses["GET /api/v1/projects"].([]map[string]any)[0]["links"] = projectLinks
	h.c.responses["GET /api/v1/projects/docs-acme"].(map[string]any)["links"] = projectLinks
	h.press("r", "o")
	h.wantOpened(opened, "https://docs-acme.pages.test")

	// Several links: a menu with every URL, the main one first.
	h.press("g")
	h.wantView("› Site", "https://docs-acme.pages.test", "Repository", repoURL, "Namespace", "Production branch", repoURL+"/tree/main")
	h.choose("Site", "Repository")
	h.wantOpened(opened, repoURL)
	h.press("g", "esc")
	h.wantView("Cancelled.")

	// Without forge links only the site is left, which opens at once.
	h.press("j", "g")
	h.wantOpened(opened, "https://spa-acme.pages.test")

	// On the overview each row leads to its own page, others to the site.
	h.press("k", "enter")
	for name, want := range map[string]string{
		"Repository": repoURL, "Namespace": "https://fakeforge/acme", "Production branch": repoURL + "/tree/main", "Previews": "https://docs-acme.pages.test",
	} {
		h.selectRow(name)
		h.press("o")
		h.wantOpened(opened, want)
	}
	h.selectRow("Previews")
	h.press("g")
	h.choose("Site", "Namespace")
	h.wantOpened(opened, "https://fakeforge/acme")

	// Previews lead to their site and pull request. A pending one has no site yet.
	h.c.responses["GET /api/v1/projects/docs-acme/previews"] = []map[string]any{
		{"number": 4, "url": "https://pr-4.docs-acme.pages.test", "pull_request_url": repoURL + "/pull/4"},
		{"number": 5, "pull_request_url": repoURL + "/pull/5"},
	}
	h.press("3", "o")
	h.wantOpened(opened, "https://pr-4.docs-acme.pages.test")
	h.press("g")
	h.choose("Preview site", "Pull request")
	h.wantOpened(opened, repoURL+"/pull/4")
	h.press("j", "o")
	h.wantOpened(opened, repoURL+"/pull/5")
	h.press("esc")

	// Forge profiles: namespaces, their members, users with every identity, and your own.
	h.c.responses["GET /api/v1/namespaces"].([]map[string]any)[0]["forge_url"] = "https://fakeforge/acme"
	h.c.responses["GET /api/v1/memberships?namespace=fakeforge%2Facme"].([]map[string]any)[0]["forge_url"] = "https://fakeforge/alice"
	h.press("2", "o")
	h.wantOpened(opened, "https://fakeforge/acme")
	h.press("enter", "g")
	h.wantOpened(opened, "https://fakeforge/alice")
	h.press("esc")
	h.c.responses["GET /api/v1/users"].([]map[string]any)[0]["identities"] = []map[string]any{
		{"forge": "fakeforge", "username": "alice", "forge_url": "https://fakeforge/alice"},
		{"forge": "gone", "username": "alice"},
		{"forge": "other", "username": "al", "forge_url": "https://other/al"},
	}
	h.press("4", "o")
	h.wantOpened(opened, "https://fakeforge/alice")
	h.press("g")
	if strings.Contains(h.m.View(), "gone/alice") {
		t.Fatalf("lists an identity without a page:\n%s", h.m.View())
	}
	h.choose("fakeforge/alice", "other/al")
	h.wantOpened(opened, "https://other/al")
	h.c.responses["GET /api/v1/me"].(map[string]any)["identities"].([]map[string]any)[0]["forge_url"] = "https://fakeforge/me"
	h.press("6", "o")
	h.wantOpened(opened, "https://fakeforge/me")
	h.c.responses["GET /api/v1/repositories"] = []map[string]any{{"repo": "fakeforge/acme/docs", "forge_url": repoURL, "namespace_url": "https://fakeforge/acme"}}
	h.press("8", "o")
	h.wantOpened(opened, repoURL)
	h.press("g")
	h.choose("Repository", "Namespace")
	h.wantOpened(opened, "https://fakeforge/acme")
}

// A deployer chooses the ref and commit freely. They must not control the terminal, and a narrow one
// still shows long values in full.
func TestHostileDeployment(t *testing.T) {
	h := newHarness(t, "member")
	h.withDeployments()
	sha := strings.Repeat("0123456789", 6) + "wxyz"
	for _, d := range h.c.responses["GET /api/v1/projects/docs-acme/deployments"].([]map[string]any) {
		d["ref"] = "\x1b]0;owned\a\u202e"
	}
	h.c.responses["GET /api/v1/projects/docs-acme/deployments/9"].(map[string]any)["ref"] = "\x1b[2J"
	h.c.responses["GET /api/v1/projects/docs-acme/deployments/9"].(map[string]any)["commit_sha"] = sha
	h.m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	h.press("enter", "2")
	if v := h.m.View(); strings.Contains(v, "\x1b]0") || strings.Contains(v, "\u202e") {
		t.Fatalf("raw escape sequence:\n%q", v)
	}
	h.press("enter")
	if v := h.m.View(); strings.Contains(v, "\x1b[2J") {
		t.Fatalf("raw escape sequence:\n%q", v)
	}
	h.wantView(sha[:38], sha[38:])

	// It wraps again when the terminal changes, with the cursor on the same field.
	h.press("down", "down", "down")
	field := func() string { r, _ := h.m.current().selected(); return r.key }
	if field() != "Commit" {
		t.Fatalf("selected %q", field())
	}
	for _, width := range []int{120, 45, 60} {
		h.m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		cut := min(width-22, 56)
		h.wantView(sha[:cut], sha[cut:min(2*cut, len(sha))])
		if field() != "Commit" {
			t.Fatalf("selected %q at %d columns", field(), width)
		}
	}
}

func TestNoLinks(t *testing.T) {
	h := newHarness(t, "admin")
	opened := h.withBrowser(nil)
	h.wantView("o open link", "g links")
	h.press("3")
	for _, k := range []string{"o", "g"} {
		h.m.setStatus("", false)
		h.press(k)
		h.wantView("No links here.")
	}
	if v := h.m.View(); len(*opened) > 0 || h.m.dialog != nil || strings.Contains(v, "o open link") || strings.Contains(v, "g links") {
		t.Fatalf("opened %v:\n%s", *opened, v)
	}
	h.press("?")
	h.wantView("open link", "links")
}

func TestDeploymentLinksAndDetails(t *testing.T) {
	h := newHarness(t, "member")
	opened := h.withBrowser(nil)
	h.withDeployments()
	h.press("enter", "2")
	h.wantView("REF", "ACTOR", "feature/login", "alice", "PR 42", "project token 5")

	// The CI run is the main link, or else the commit. A pull request that is also the ref is listed once.
	h.press("o")
	h.wantOpened(opened, repoURL+"/actions/runs/555")
	h.press("g")
	h.wantView("CI run", "Commit", "Ref", "Workflow", "Triggered by", "https://fakeforge/alice")
	h.choose("CI run", "Workflow")
	h.wantOpened(opened, repoURL+"/actions/workflows/pages.yml")
	h.press("j", "o")
	h.wantOpened(opened, repoURL+"/commit/bbbb")
	h.press("g")
	if v := h.m.View(); strings.Count(v, "/pull/42") != 1 {
		t.Fatalf("lists the pull request twice:\n%s", v)
	}
	h.press("esc", "j", "o")
	h.wantView("No links here.")

	// Details: every row leads to its own page only.
	h.press("k", "k", "enter")
	h.wantView("docs-acme › Deployment 9", "Environment", "production", "Status", "Commit", "aaaaaaaaaaaaaaaaaaaaaaaa", "Ref", "feature/login",
		"CI run", "#128", "Workflow", "Pages", "Triggered by", "alice", "CI issuer", "https://token.fakeforge", "CI subject", "repo:acme/docs:ref:refs/heads/feature/login",
		"CI event", "push", "Files", "3 (2.0 KiB)", "Created", "R roll back to it")
	if strings.Contains(h.m.View(), "Pull request") {
		t.Fatal("shows a pull request for a production deployment")
	}
	for name, want := range map[string]string{
		"Commit": repoURL + "/commit/aaaa", "Ref": repoURL + "/tree/feature/login", "CI run": repoURL + "/actions/runs/555", "Triggered by": "https://fakeforge/alice",
	} {
		h.selectRow(name)
		h.press("o")
		h.wantOpened(opened, want)
	}
	h.selectRow("Status")
	h.press("o")
	h.wantView("No links here.")

	// Without a recorded CI run the fields it would fill are missing.
	h.press("esc", "j", "enter")
	h.wantView("Pull request", "PR 42", "CI subject", "old")
	for _, field := range []string{"CI run", "Workflow", "Triggered by", "CI issuer", "CI event"} {
		if strings.Contains(h.m.View(), field) {
			t.Errorf("shows an empty %q", field)
		}
	}

	// Rolling back works here too, and shows the new state.
	h.press("esc", "j", "enter")
	h.wantView("Triggered by", "project token 5")
	h.c.responses["GET /api/v1/projects/docs-acme"].(map[string]any)["active_deployment"] = 9
	h.c.responses["POST /api/v1/projects/docs-acme/rollback"] = func() any {
		h.c.responses["GET /api/v1/projects/docs-acme/deployments/7"].(map[string]any)["status"] = "active"
		return map[string]any{"project": "docs-acme"}
	}
	h.press("R")
	h.wantView("Serve deployment 7 as production of docs-acme?")
	h.press("y")
	h.wantView("now serves deployment 7.", "docs-acme › Deployment 7", "active")
}

func TestFailingBrowser(t *testing.T) {
	h := newHarness(t, "member")
	h.withBrowser(errors.New("xdg-open failed: exit status 3"))
	h.press("o")
	h.wantView("No browser opened", "xdg-open failed: exit status 3", "https://docs-acme.pages.test", "enter to close")
	h.press("enter")
	if h.m.dialog != nil || strings.Contains(h.m.View(), "Opening") {
		t.Fatalf("after closing:\n%s", h.m.View())
	}

	// A browser that takes its time doesn't block, and its failure doesn't replace another dialog.
	release := make(chan struct{})
	h.m.opts.Open = func(string) error { <-release; return errors.New("no browser") }
	_, cmd := h.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	h.wantView("Opening https://docs-acme.pages.test…")
	h.press("n")
	close(release)
	h.exec(cmd)
	h.input("")
	h.wantView("No browser opened for https://docs-acme.pages.test")
}

// URLs are shown whole: the dialog grows for them, and one that is wider than the terminal is broken into
// lines with nothing else on them.
func TestLongURLs(t *testing.T) {
	h := newHarness(t, "member")
	h.withDeployments()
	h.press("enter", "2")
	long := repoURL + "/actions/runs/" + strings.Repeat("0123456789", 3) + "/attempts/1-of-many"
	h.c.responses["GET /api/v1/projects/docs-acme/deployments"].([]map[string]any)[0]["links"].(map[string]any)["run"] = long
	h.press("r")
	h.m.Update(tea.WindowSizeMsg{Width: len(long) + 8, Height: 30})
	h.press("g")
	h.wantView("  " + long)
	h.press("esc")

	for _, open := range []func(){
		func() { h.press("g") },
		func() { h.withBrowser(errors.New("no browser")); h.press("esc", "o") },
	} {
		h.m.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
		open()
		h.wantView(long[:50] + "\n" + long[50:])
	}
	h.press("esc", "g", "up")
	h.wantView("› Triggered by", "https://fakeforge/alice") // the whole choice stays in sight
	h.m.Update(tea.WindowSizeMsg{Width: 1, Height: 1})
	h.m.View()
	h.press("esc")

	// A URL that is taller than the dialog can be read to its end, and the cursor still moves.
	tall := repoURL + "/" + strings.Repeat("x", 900) + "-the-end"
	h.c.responses["GET /api/v1/projects/docs-acme/deployments"].([]map[string]any)[0]["links"].(map[string]any)["run"] = tall
	h.m.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
	h.press("r", "g")
	h.wantView("› CI run", "pgup/pgdn")
	for range 10 {
		h.press("pgdown")
	}
	h.wantView("-the-end")
	h.press("down")
	h.wantView("› Commit")
	h.choose("Commit", "Commit")
}

// Every tab stays reachable, and the help and quit keys stay visible, on an 80-column terminal.
func TestNarrowTerminal(t *testing.T) {
	h := newHarness(t, "admin")
	h.c.responses["GET /api/v1/repositories"] = []map[string]any{}
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.wantView("1 Projects", "›", "? help", "q quit", "1–2 of 2")
	h.press("8")
	h.wantView("8 Repositories", "‹", "? help", "q quit")
	h.press("4")
	h.wantView("4 Users", "enter open", "…", "? help", "q quit")
	h.press("1", "enter")
	h.wantView("forge-pages › docs-acme", "5 Domains", "esc back")

	// Narrower ones drop columns instead of breaking lines.
	h.press("esc")
	h.m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	for i, s := range h.m.group().screens {
		h.exec(h.m.activate(h.m.group(), i))
		width := 0
		for _, c := range s.table.Columns() {
			if c.Width > 0 {
				width += c.Width + 2
			}
		}
		if width > 60 {
			t.Errorf("%s is %d wide on 60 columns", s.def.title, width)
		}
		h.wantView("? help")
	}

	// Deployments show the ref and the actor only where there is room.
	h.withDeployments()
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.press("1", "enter", "2")
	h.wantView("COMMIT", "SIZE", "CREATED", "o open link", "g links", "R roll back to it", "? help", "esc back")
	if v := h.m.View(); strings.Contains(v, "ACTOR") || strings.Contains(v, "REF") {
		t.Fatalf("80 columns:\n%s", v)
	}
	h.press("enter")
	h.wantView("CI subject", "refs/heads/feature/login")
}

// A search without matches says so instead of claiming that nothing exists.
func TestSearchWithoutMatches(t *testing.T) {
	h := newHarness(t, "member")
	h.c.responses["GET /api/v1/projects?q=zz"] = []map[string]any{}
	h.press("/", "z", "z", "enter")
	h.wantView("No matches for “zz”.", "/zz")
	// Rows that come back are selected again, so keys act on them.
	h.press("esc")
	if r, ok := h.m.current().selected(); !ok || r.key != "docs-acme" {
		t.Fatalf("selected %+v, %v", r, ok)
	}
	h.press("/", "z", "z", "enter")
	// Another tab doesn't show this one's search.
	h.press("2")
	if strings.Contains(h.m.View(), "/zz") {
		t.Fatalf("the search leaks into another tab:\n%s", h.m.View())
	}
}

// Actions change more than their own tab: the others load again when they're shown.
func TestActionsRefreshOtherTabs(t *testing.T) {
	h := newHarness(t, "admin")
	h.press("2")
	h.c.responses["GET /api/v1/namespace-impact?namespace=fakeforge%2Facme&page_size=100"] = []map[string]any{}
	h.press("D")
	h.input("").SetValue("fakeforge/acme")
	h.c.responses["GET /api/v1/projects"] = []map[string]any{{"name": "left-over"}}
	h.press("enter", "1")
	h.wantView("left-over")
	if strings.Contains(h.m.View(), "docs-acme") {
		t.Fatal("still lists a deleted project")
	}
}

// Dialogs fit an 80×24 terminal, down to the line that says how to close them.
func TestDialogsFit(t *testing.T) {
	h := newHarness(t, "admin")
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i := range h.m.group().screens {
		h.m.group().active = i
		h.press("?")
		h.wantView("ctrl+c", "On this screen", "esc to close")
		h.press("esc")
	}
	for _, kind := range []string{"github", "gitlab", "forgejo", ""} {
		h.m.dialog = &revealDialog{title: "Save these passwords now", body: "Production: one\nPreviews: two\n\n" + registrationGuide(kind, "https://pages.test")}
		h.wantView("Production: one", "enter to close")
	}
}

// Only one action runs at a time, and its result finds the screen as it was: nothing opens on top of a
// secret, and q doesn't quit before it is shown.
func TestOneActionAtATime(t *testing.T) {
	h := newHarness(t, "admin")
	h.press("3")
	h.c.responses["POST /api/v1/invites"] = map[string]any{"id": 9, "code": "inv-secret", "role": "member", "expires_at": "2026-01-08T00:00:00Z"}
	h.press("n")
	_, running := h.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, k := range []string{"n", "?", "/"} {
		h.press(k)
		h.wantView("Still working")
		if h.m.dialog != nil || h.m.filtering {
			t.Fatalf("%s did something while an action runs", k)
		}
	}
	if msg := h.press("q"); msg != nil {
		t.Fatalf("q while an action runs: %T", msg)
	}
	h.exec(running)
	h.wantView("inv-secret")
	if n := len(slices.DeleteFunc(slices.Clone(h.c.calls), func(c string) bool { return c != "POST /api/v1/invites" })); n != 1 {
		t.Fatalf("created %d invites", n)
	}
}

// After an action fails the list loads again: it may be out of date, or the action failed halfway.
func TestFailedActionRefreshes(t *testing.T) {
	h := newHarness(t, "member")
	h.press("enter", "3")
	h.wantView("pr-4")
	h.c.responses["DELETE /api/v1/projects/docs-acme/previews/4"] = apierr.NotFound("preview_not_found", "no such preview")
	h.c.responses["GET /api/v1/projects/docs-acme/previews"] = []map[string]any{}
	h.press("d", "y")
	h.wantView("no such preview", "No previews.")
}

// Another page starts at its first row.
func TestPageTurnStartsAtTheTop(t *testing.T) {
	h := newHarness(t, "member")
	page := func(n int) apitypes.Page[apitypes.Project] {
		p := apitypes.Page[apitypes.Project]{Page: n, PageSize: 25, Total: 50}
		for i := range 25 {
			p.Items = append(p.Items, apitypes.Project{Name: fmt.Sprintf("p%d-%02d", n, i)})
		}
		return p
	}
	h.c.responses["GET /api/v1/projects"], h.c.responses["GET /api/v1/projects?page=2"] = page(1), page(2)
	h.press("r", "down", "down", "]")
	if r, _ := h.m.current().selected(); r.key != "p2-00" {
		t.Fatalf("page 2 starts on %s", r.key)
	}
}

func TestTLSTabNeedsManagedCertificates(t *testing.T) {
	m := newModel(context.Background(), Options{}, apitypes.Me{Account: apitypes.Account{Role: apitypes.RoleAdmin}}, apitypes.ServerInfo{})
	for _, s := range m.group().screens {
		if s.def.title == "TLS" {
			t.Fatal("shows a TLS tab without managed certificates")
		}
	}
}

// A dialog that doesn't fit scrolls; its input stays in sight.
func TestTallDialogs(t *testing.T) {
	h := newHarness(t, "admin")
	h.m.Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	impact := make([]map[string]any, 60)
	for i := range impact {
		impact[i] = map[string]any{"kind": "project", "name": fmt.Sprintf("project-%02d", i), "action": "delete"}
	}
	h.c.responses["GET /api/v1/namespace-impact?namespace=fakeforge%2Facme&page_size=100"] = apitypes.Page[map[string]any]{Page: 1, PageSize: 100, Total: 60, Items: impact}
	h.press("2", "D")
	h.wantView("Disable fakeforge/acme", "↑/↓ 1–", "enter to continue")
	for range 40 {
		h.press("down")
		h.m.View()
	}
	h.wantView("Type fakeforge/acme", "enter to continue")
	for range 3 {
		h.press("up")
	}
	h.wantView("project-59", "enter to continue")
	h.input("").SetValue("fakeforge/acme")
	h.press("enter")
	h.wantView("Disabled fakeforge/acme and deleted")

	// The choice under the cursor stays in sight.
	h.m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	h.m.open(newChoiceDialog(&pending{}, choices{prompt: "Pick", options: []option{{value: "one"}, {value: "two"}, {value: "three"}, {value: "four"}, {value: "five"}}}))
	h.press("down", "down", "down", "down")
	h.wantView("› five")
	h.press("down")
	h.wantView("› one")
	h.press("esc")

	// No size panics.
	for _, size := range []tea.WindowSizeMsg{{Width: 1, Height: 1}, {Width: 10, Height: 4}, {Width: 30, Height: 8}, {Width: 200, Height: 6}} {
		h.m.Update(size)
		h.m.View()
		h.press("?")
		h.m.View()
		h.press("esc")
	}
}

// The dashboard and the terminal UI suggest the same deploy steps.
func TestSnippetsMatchDashboard(t *testing.T) {
	b, err := os.ReadFile("../../../web/projects/management/src/features/ci-snippets.ts")
	if err != nil {
		t.Fatal(err)
	}
	web := strings.NewReplacer("${server}", "https://pages.test", `\${{`, "${{").Replace(string(b))
	for _, kind := range []string{"github", "gitlab", "forgejo", ""} {
		if s := deploySnippet(kind, "https://pages.test"); !strings.Contains(web, "`"+s+"`") {
			t.Errorf("%q differs from the dashboard:\n%s", kind, s)
		}
	}
}
