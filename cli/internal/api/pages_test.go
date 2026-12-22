package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestCollectionTraversal(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{true: "later error", false: "all pages"}[fail], func(t *testing.T) {
			var sizes []string
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				sizes = append(sizes, r.URL.Query().Get("page_size"))
				n := 1
				if r.URL.Query().Get("page") == "2" {
					n = 2
				}
				if fail && n == 2 {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				p := apitypes.Page[apitypes.User]{Page: n, PageSize: 100, Total: 101}
				for i := (n - 1) * 100; i < min(n*100, 101); i++ {
					p.Items = append(p.Items, apitypes.User{Account: apitypes.Account{ID: int64(i + 1)}})
				}
				_ = json.NewEncoder(w).Encode(p)
			}))
			defer s.Close()
			c := New(s.URL)
			users, err := c.Users(t.Context(), ListOptions{})
			if fail {
				if err == nil || users.Items != nil {
					t.Fatal("expected later-page failure")
				}
				return
			}
			if err != nil || len(users.Items) != 101 || users.Total != 101 || users.Items[100].ID != 101 {
				t.Fatalf("users %d of %d: %v", len(users.Items), users.Total, err)
			}

			one, err := c.Users(t.Context(), ListOptions{Page: 2})
			if err != nil || len(one.Items) != 1 || one.Items[0].ID != 101 {
				t.Fatal("single page")
			}
			// A traversal asks for the largest pages; an explicit page keeps the server default.
			if !slices.Equal(sizes, []string{"100", "100", ""}) {
				t.Fatalf("page sizes %q", sizes)
			}
		})
	}
}

// A server behind a path prefix keeps it.
func TestServerPathPrefix(t *testing.T) {
	var got string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer s.Close()
	for server, want := range map[string]string{s.URL: "/api/v1/projects/docs", s.URL + "/pages": "/pages/api/v1/projects/docs"} {
		if _, err := New(server).Project(t.Context(), "docs"); err != nil || got != want {
			t.Errorf("%s: requested %q, %v", server, got, err)
		}
	}
}
