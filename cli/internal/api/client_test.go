package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestClient(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v1/projects/docs":
			_ = json.NewEncoder(w).Encode(apitypes.Project{Name: "docs"})
		case "DELETE /api/v1/tokens/3":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(apitypes.ErrorResponse{Error: &apierr.Error{Code: "not_found", Message: "nope", Hint: "try again"}})
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := New(srv.URL, WithToken("s3cret"))

	if p, err := c.Project(ctx, "docs"); err != nil || p.Name != "docs" {
		t.Fatalf("Project: %+v, %v", p, err)
	}
	if err := c.Anonymous().RevokeToken(ctx, 3); err != nil {
		t.Fatal(err)
	}
	_, err := c.Projects(ctx, ListOptions{})
	if e, ok := apierr.As(err); !ok || e.Status != http.StatusNotFound || e.Code != "not_found" || e.Hint != "try again" {
		t.Fatalf("error: %#v", err)
	}
	if len(auth) != 3 || auth[0] != "Bearer s3cret" || auth[1] != "" || auth[2] != "Bearer s3cret" {
		t.Fatalf("authorization headers %q", auth)
	}
	if !c.HasToken() || c.Anonymous().HasToken() || c.Server() != srv.URL {
		t.Fatal("copies must not change the original")
	}
}
