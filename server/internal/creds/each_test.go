package creds

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/forge"
)

func TestRepoLookupErrorRedactsPrivateDetails(t *testing.T) {
	const path = "private/repo"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"response", fmt.Errorf("GET /repos/%s: %w", path, &forge.HTTPError{StatusCode: http.StatusServiceUnavailable}), "status=503"},
		{"transport", fmt.Errorf("forge: %w", &url.Error{Op: "Get", URL: "https://forge/repos/" + path, Err: errors.New("connection refused")}), "transport_error=true"},
		{"other", errors.New("unexpected body: " + path), "repository lookup failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs strings.Builder
			s := Service{Log: slog.New(slog.NewTextHandler(&logs, nil))}
			got := s.repoLookupError("example.org", tc.err)
			if got.Status != http.StatusBadGateway || got.Code != "forge_error" || got.Error() != "repository lookup failed" {
				t.Errorf("unexpected client error: %+v", got)
			}
			line := logs.String()
			if strings.Contains(line, path) || !strings.Contains(line, "forge=example.org") || !strings.Contains(line, tc.want) {
				t.Errorf("unexpected lookup warning: %s", line)
			}
		})
	}
}
