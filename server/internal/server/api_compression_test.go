package server_test

import (
	"compress/gzip"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Lists shrink a lot, and the server may have no proxy in front that compresses.
func TestAPIResponsesAreCompressed(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	e.mustDeploy(e.mint("acme/spa", main), apitypes.DeployRequest{}, site{"index.html": "x"})
	get := func(path, accept string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.url+path, nil)
		req.Header.Set("Authorization", "Bearer "+alice)
		req.Header.Set("Accept-Encoding", accept)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	resp := get(apitypes.ProjectsPath, "gzip")
	if resp.Header.Get("Content-Encoding") != "gzip" || len(resp.Header.Values("ETag")) != 0 || resp.Header.Get("Vary") != "Accept-Encoding" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("list headers %v", resp.Header)
	}
	body, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Items []apitypes.Project }
	if err := json.NewDecoder(body).Decode(&list); err != nil || len(list.Items) != 2 {
		t.Fatalf("%d projects, %v", len(list.Items), err)
	}
	if got := get(apitypes.ProjectsPath, "identity").Header.Get("Content-Encoding"); got != "" {
		t.Errorf("identity got %q", got)
	}
}
