package tokenscope

import (
	"slices"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestNormalize(t *testing.T) {
	for _, tc := range []struct {
		in      []string
		preview int64
		want    []string
		code    string
	}{
		{nil, 0, []string{PreviewDeploy}, ""},
		{[]string{}, 7, []string{PreviewDeploy}, ""},
		{[]string{ProductionDeploy, PreviewRead, PreviewRead}, 0, []string{PreviewRead, ProductionDeploy}, ""},
		{[]string{PreviewRead, PreviewDeploy, ProductionRead, ProductionDeploy}, 0, []string{PreviewRead, PreviewDeploy, ProductionRead, ProductionDeploy}, ""},
		{[]string{PreviewRead}, 3, []string{PreviewRead}, ""},
		{[]string{ProductionRead}, 3, nil, "invalid_token_scopes"},
		{[]string{PreviewRead, ProductionDeploy}, 3, nil, "invalid_token_scopes"},
		{[]string{"preview:write"}, 0, nil, "invalid_scope"},
		{[]string{"admin"}, 0, nil, "invalid_scope"},
		{nil, -1, nil, "invalid_preview"},
		{nil, 9_999_999_999, []string{PreviewDeploy}, ""},
		{nil, 10_000_000_000, nil, "invalid_preview"},
	} {
		got, err := Normalize(tc.in, tc.preview)
		if tc.code != "" {
			e, ok := apierr.As(err)
			if !ok || e.Code != tc.code {
				t.Errorf("Normalize(%v, %d) = %v, %v; want %s", tc.in, tc.preview, got, err, tc.code)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("Normalize(%v, %d) = %v, %v; want %v", tc.in, tc.preview, got, err, tc.want)
		}
	}
}

func TestRequire(t *testing.T) {
	pr := int64(4)
	bound := &db.DeployToken{Scopes: "preview:read preview:deploy", PreviewNumber: &pr}
	free := &db.DeployToken{Scopes: "production:read"}
	for _, tc := range []struct {
		t     *db.DeployToken
		scope string
		n     int
		code  string
	}{
		{bound, PreviewRead, 4, ""},
		{bound, PreviewDeploy, 4, ""},
		{bound, PreviewRead, 5, "preview_mismatch"},
		{bound, ProductionRead, 0, "scope_missing"},
		{free, ProductionRead, 0, ""},
		{free, ProductionDeploy, 0, "scope_missing"},
		{free, PreviewRead, 1, "scope_missing"},
	} {
		err := Require(tc.t, tc.scope, tc.n)
		got := ""
		if e, ok := apierr.As(err); ok {
			got = e.Code
		}
		if got != tc.code {
			t.Errorf("Require(%q, %s, %d) = %v, want %q", tc.t.Scopes, tc.scope, tc.n, err, tc.code)
		}
	}
}
