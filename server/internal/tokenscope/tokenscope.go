// Package tokenscope validates, stores and checks the scopes of project tokens (spec 11.5,
// ADR-0012). Scopes are immutable: changing them means replacing the token.
package tokenscope

import (
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Scopes, see apitypes.
const (
	PreviewRead      = apitypes.ScopePreviewRead
	PreviewDeploy    = apitypes.ScopePreviewDeploy
	ProductionRead   = apitypes.ScopeProductionRead
	ProductionDeploy = apitypes.ScopeProductionDeploy
)

// Normalize validates requested scopes and an optional PR binding (0: none) and returns them in
// canonical order. No scopes means the default, preview:deploy. Unknown scopes and production scopes
// on a PR-bound token are rejected.
func Normalize(scopes []string, preview int64) ([]string, error) {
	if preview != 0 && !apitypes.ValidPreviewNumber(preview) {
		return nil, apierr.BadRequest("invalid_preview", "the token's pull/merge request must be between 1 and %d", apitypes.MaxPreviewNumber)
	}
	if len(scopes) == 0 {
		scopes = apitypes.DefaultTokenScopes
	}
	var out []string
	for _, want := range apitypes.TokenScopes {
		if slices.Contains(scopes, want) {
			out = append(out, want)
		}
	}
	for _, s := range scopes {
		if !slices.Contains(apitypes.TokenScopes, s) {
			return nil, apierr.BadRequest("invalid_scope", "unknown token scope %q", s).
				WithHint("Scopes: %s", strings.Join(apitypes.TokenScopes, ", "))
		}
	}
	if preview > 0 && (slices.Contains(out, ProductionRead) || slices.Contains(out, ProductionDeploy)) {
		return nil, apierr.BadRequest("invalid_token_scopes", "a token restricted to one pull/merge request can't have production scopes")
	}
	return out, nil
}

// Encode stores scopes as a space-separated set.
func Encode(scopes []string) string { return strings.Join(scopes, " ") }

// Of returns a token's scopes.
func Of(t *db.DeployToken) []string { return strings.Fields(t.Scopes) }

// Has reports whether a token has a scope.
func Has(t *db.DeployToken, scope string) bool { return slices.Contains(Of(t), scope) }

// AllowsPreview reports whether a token's PR binding admits preview n.
func AllowsPreview(t *db.DeployToken, n int) bool {
	return t.PreviewNumber == nil || *t.PreviewNumber == int64(n)
}

// Require checks that a token may perform an operation needing scope on the environment of preview n
// (0: production).
func Require(t *db.DeployToken, scope string, n int) error {
	if !Has(t, scope) {
		return apierr.Forbidden("scope_missing", "this project token lacks the %s scope", scope).
			WithHint("Create a token with the scopes this job needs: git pages token create <repo> --scope %s", scope)
	}
	if n > 0 && !AllowsPreview(t, n) {
		return apierr.Forbidden("preview_mismatch", "this project token is restricted to PR #%d, not #%d", *t.PreviewNumber, n)
	}
	return nil
}
