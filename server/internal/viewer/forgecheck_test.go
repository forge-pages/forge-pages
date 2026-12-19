package viewer

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// A refresh the forge rejects means signing in again; a refresh that fails transiently is 503, so
// a forge outage or rate limit never logs viewers out.
func TestRefreshFailures(t *testing.T) {
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0)
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   verdict
	}{
		{"server error", http.StatusBadGateway, `bad gateway`, unavailable},
		{"rate limited", http.StatusTooManyRequests, `{"error": "rate_limited"}`, unavailable},
		{"temporarily unavailable", http.StatusBadRequest, `{"error": "temporarily_unavailable"}`, unavailable},
		{"revoked refresh token", http.StatusBadRequest, `{"error": "invalid_grant"}`, reauth},
		{"GitHub-style rejection", http.StatusOK, `{"error": "bad_refresh_token"}`, reauth},
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/login/oauth/access_token" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, tt.body)
		}))
		v := &Service{
			Cfg: &config.Server{PublicURL: "http://pages.test"}, Box: box, HTTPClient: ts.Client(),
			Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now },
		}
		f := forge.New(config.Forge{
			Host: "forge.test", Type: config.ForgeGitHub, URL: ts.URL, APIURL: ts.URL,
			OAuth: config.OAuth{ClientID: "c", ClientSecret: "s"},
		}, ts.Client())
		ident := db.ViewerIdentity{
			Forge: "forge.test", AccessToken: box.Seal("old"), RefreshToken: box.Seal("refresh"),
			TokenExpiry: store.Ptr(now.Add(-time.Hour).Unix()),
		}
		if _, got := v.identityToken(context.Background(), f, ident); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
		ts.Close()
	}
}
