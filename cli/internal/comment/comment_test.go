package comment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/cli/internal/cienv"
)

// TestUpsertPages finds the existing comment on a later page and updates it in place.
func TestUpsertPages(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Header.Get("Authorization") != "Bearer ghs_x" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		if r.Method != http.MethodGet {
			return
		}
		var list []map[string]any
		if r.URL.Query().Get("page") == "1" {
			for i := range forgejoPerPage {
				list = append(list, map[string]any{"id": i, "body": "other"})
			}
		} else {
			list = append(list, map[string]any{"id": 99, "body": "x\n" + Marker})
		}
		_ = json.NewEncoder(w).Encode(list)
	}))
	defer srv.Close()
	env := cienv.Detect(func(k string) string {
		return map[string]string{
			"GITHUB_ACTIONS": "true", "GITHUB_REPOSITORY": "acme/docs", "GITHUB_REF": "refs/pull/9/merge",
			"GITHUB_EVENT_NAME": "pull_request", "GITHUB_TOKEN": "ghs_x", "GITHUB_API_URL": srv.URL,
		}[k]
	})
	if err := Upsert(context.Background(), env, Body(Info{URL: "https://pr-9.docs.test", SHA: strings.Repeat("a", 40), Time: time.Now()})); err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf("GET /repos/acme/docs/issues/9/comments?per_page=%d&limit=%d&page=1", perPage, forgejoPerPage),
		fmt.Sprintf("GET /repos/acme/docs/issues/9/comments?per_page=%d&limit=%d&page=2", perPage, forgejoPerPage),
		"PATCH /repos/acme/docs/issues/comments/99",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(calls, "\n"))
	}
}

func TestBodyAccess(t *testing.T) {
	for mode, want := range map[string]string{
		"private":  "| Access | 🔒 private: sign in with the forge",
		"password": "| Access | 🔑 password protected: ask the maintainers for the password |",
		"public":   "| Access | public |",
	} {
		b := Body(Info{URL: "https://pr-1.docs.example.com", Project: "docs", Environment: "pr-1", Access: mode})
		if !strings.Contains(b, want) {
			t.Errorf("%s: %q", mode, b)
		}
		// The comment links the clean URL only: no codes, tokens or passwords.
		if strings.Contains(b, "?") || strings.Contains(b, "fp_") {
			t.Errorf("%s: credentials in %q", mode, b)
		}
	}
	if b := Body(Info{URL: "https://x", Project: "docs"}); strings.Contains(b, "Access") {
		t.Errorf("an older server's result shows access: %q", b)
	}
}

func TestBodyShortensSHA(t *testing.T) {
	if b := Body(Info{SHA: "0123456789abcdef0123"}); !strings.Contains(b, "`0123456789ab`") {
		t.Fatal(b)
	}
}
