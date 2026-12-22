package fakeforge

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ff, err := New("http://"+ts.Listener.Addr().String(), DefaultState())
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = ff
	ts.Start()
	t.Cleanup(ts.Close)
	return ff, ts
}

func get(t *testing.T, u string) (int, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestDefaultStateIsSeed(t *testing.T) {
	st := DefaultState()
	if len(st.Users) == 0 || len(st.Orgs) == 0 || len(st.Repos) == 0 {
		t.Fatalf("embedded seed is incomplete: %+v", st)
	}
	path := filepath.Join(t.TempDir(), "seed.yml")
	if err := os.WriteFile(path, defaultSeed, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Repos) != len(st.Repos) || loaded.Repos[0].Permissions["bob"] != st.Repos[0].Permissions["bob"] {
		t.Fatalf("LoadState(seed.yml) = %+v, DefaultState() = %+v", loaded, st)
	}
}

func TestLoadStateRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seed.yml")
	if err := os.WriteFile(path, []byte("users: []\nteams: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(path); err == nil || !strings.Contains(err.Error(), "teams") {
		t.Fatalf("LoadState with an unknown field: err = %v", err)
	}
}

func TestPagesRender(t *testing.T) {
	ff, ts := newTestServer(t)
	for _, path := range []string{"/", "/login/device", "/comments"} {
		if code, body := get(t, ts.URL+path); code != http.StatusOK || !strings.Contains(body, "<h1>fakeforge</h1>") {
			t.Errorf("GET %s: %d %q", path, code, body)
		}
	}
	if code, _ := get(t, ts.URL+"/nope"); code != http.StatusNotFound {
		t.Errorf("GET /nope: %d", code)
	}

	// The authorize page lists every user and escapes the client ID.
	q := url.Values{"client_id": {"<script>"}, "redirect_uri": {"http://localhost/cb"}}
	_, body := get(t, ts.URL+"/login/oauth/authorize?"+q.Encode())
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("client_id not escaped: %s", body)
	}
	for _, u := range DefaultState().Users {
		if !strings.Contains(body, "&user="+u.Login) {
			t.Errorf("authorize page lacks user %s: %s", u.Login, body)
		}
	}

	// Comment bodies are shown escaped.
	ff.mu.Lock()
	ff.comments = append(ff.comments, &Comment{ID: 1, Repo: "acme/docs", Number: 3, Body: "<b>hi</b>", User: User{Login: "alice"}})
	ff.mu.Unlock()
	_, body = get(t, ts.URL+"/comments")
	if !strings.Contains(body, "acme/docs #3") || !strings.Contains(body, "&lt;b&gt;hi&lt;/b&gt;") {
		t.Errorf("comments page: %s", body)
	}
}

func TestDeviceFlow(t *testing.T) {
	_, ts := newTestServer(t)
	resp, err := http.PostForm(ts.URL+"/login/device/code", url.Values{"client_id": {"forge-pages"}})
	if err != nil {
		t.Fatal(err)
	}
	var dc struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	err = json.NewDecoder(resp.Body).Decode(&dc)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}

	token := func() map[string]any {
		resp, err := http.PostForm(ts.URL+"/login/oauth/access_token", url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {dc.DeviceCode},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := token(); got["error"] != "authorization_pending" {
		t.Fatalf("before approval: %v", got)
	}
	if _, body := get(t, ts.URL+"/login/device"); !strings.Contains(body, dc.UserCode) {
		t.Fatalf("device page lacks pending code %s: %s", dc.UserCode, body)
	}

	resp, err = http.PostForm(ts.URL+"/login/device", url.Values{"user_code": {dc.UserCode}, "user": {"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve: %d", resp.StatusCode)
	}
	got := token()
	at, _ := got["access_token"].(string)
	if !strings.HasPrefix(at, "ffa_bob_") {
		t.Fatalf("after approval: %v", got)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v3/user", nil)
	req.Header.Set("Authorization", "Bearer "+at)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var user User
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil || user.Login != "bob" {
		t.Fatalf("/api/v3/user = %+v, %v", user, err)
	}
}

func TestDiscoveryPagesAndAffiliation(t *testing.T) {
	s, _ := newTestServer(t)
	for _, tc := range []struct{ query, want string }{
		{"?per_page=1", "acme/docs"},
		{"?per_page=1&page=2", "alice/blog"},
		{"?per_page=1&page=3", "acme/spa"},
		{"?per_page=1&page=4", ""},
		{"?affiliation=owner,collaborator", "alice/blog"},
	} {
		w := httptest.NewRecorder()
		s.apiUserRepos(w, httptest.NewRequest(http.MethodGet, "/user/repos"+tc.query, nil), apiCtx{login: "alice"})
		var repos []struct {
			FullName string `json:"full_name"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &repos); err != nil {
			t.Fatal(err)
		}
		if tc.want == "" && len(repos) == 0 {
			continue
		}
		if len(repos) != 1 || repos[0].FullName != tc.want {
			t.Errorf("%s: got %v, want %q", tc.query, repos, tc.want)
		}
	}
}
