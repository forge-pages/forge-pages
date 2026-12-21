package tokenscope

import (
	"errors"
	"slices"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

func code(err error) string {
	var e *apierr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestParse(t *testing.T) {
	got, err := Parse([]string{"preview:read, preview:deploy", "preview:read"})
	if err != nil || !slices.Equal(got, []string{"preview:read", "preview:deploy"}) {
		t.Fatalf("Parse = %v, %v", got, err)
	}
	for _, in := range [][]string{nil, {}, {""}, {" "}, {"preview:read,"}, {"a,,b"}, {"admin"}, {"Preview:Read"}} {
		if _, err := Parse(in); code(err) != "invalid_scope" {
			t.Errorf("Parse(%q) = %v, want invalid_scope", in, err)
		}
	}
}

func TestCheckPreview(t *testing.T) {
	for _, tc := range []struct {
		n      int64
		scopes []string
		want   string
	}{
		{1, []string{"preview:read"}, ""},
		{9_999_999_999, nil, ""},
		{10_000_000_000, nil, "invalid_preview"},
		{0, []string{"preview:read"}, "invalid_preview"},
		{-1, []string{"preview:read"}, "invalid_preview"},
		{4, []string{"preview:read", "production:read"}, "invalid_token_scopes"},
		{4, []string{"production:deploy"}, "invalid_token_scopes"},
	} {
		if err := CheckPreview(tc.n, tc.scopes); code(err) != tc.want {
			t.Errorf("CheckPreview(%d, %v) = %v, want %q", tc.n, tc.scopes, err, tc.want)
		}
	}
}
