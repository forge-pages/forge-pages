// Package tokenscope validates project token scopes and PR bindings before they reach the server, for
// the CLI flags and the TUI prompts alike. Anything explicitly given but empty is an error: the server
// would read a missing scope list as preview:deploy and a zero PR as "every preview", both broader than
// what was typed.
package tokenscope

import (
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Parse reads scopes from values that may each hold several, separated by commas. Duplicates are
// dropped; unknown or empty entries, and no scope at all, are rejected.
func Parse(values []string) ([]string, error) {
	hint := "Scopes: " + strings.Join(apitypes.TokenScopes, ", ")
	var out []string
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return nil, apierr.New("invalid_scope", "no scope given").WithHint("%s", hint)
		}
		for part := range strings.SplitSeq(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return nil, apierr.New("invalid_scope", "empty scope").WithHint("%s", hint)
			}
			if !slices.Contains(apitypes.TokenScopes, part) {
				return nil, apierr.New("invalid_scope", "unknown scope %q", part).WithHint("%s", hint)
			}
			if !slices.Contains(out, part) {
				out = append(out, part)
			}
		}
	}
	if len(out) == 0 {
		return nil, apierr.New("invalid_scope", "no scope given").WithHint("%s", hint)
	}
	return out, nil
}

// HasProduction reports whether scopes include a production scope.
func HasProduction(scopes []string) bool {
	return slices.Contains(scopes, apitypes.ScopeProductionRead) || slices.Contains(scopes, apitypes.ScopeProductionDeploy)
}

// CheckPreview validates a PR binding given explicitly: it must be positive and excludes production
// scopes.
func CheckPreview(preview int64, scopes []string) error {
	if !apitypes.ValidPreviewNumber(preview) {
		return apierr.New("invalid_preview", "the pull/merge request number must be positive and at most %d", apitypes.MaxPreviewNumber).
			WithHint("Leave out --preview for a token that works for every preview.")
	}
	if HasProduction(scopes) {
		return apierr.New("invalid_token_scopes", "a token bound to one preview can't have production scopes")
	}
	return nil
}
