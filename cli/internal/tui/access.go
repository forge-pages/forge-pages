package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/cli/internal/tokenscope"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// minPasswordLength mirrors the server's rule (spec 11.2).
const minPasswordLength = 8

// setAccess changes one environment's access and reports what it became.
type setAccess func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error)

// accessFlow is the dialog chain for one environment: mode, then for password mode the password
// (empty: let the server generate one) and its repetition. target names the environment.
func accessFlow(ctx context.Context, target, mode string, set setAccess) (result, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !apitypes.ValidAccessMode(mode) {
		return result{}, apierr.New("invalid_access_mode", "access must be one of %s", strings.Join(apitypes.ConfiguredAccessModes, ", "))
	}
	if mode != apitypes.AccessPassword {
		return applyAccess(ctx, target, apitypes.AccessUpdate{Mode: mode}, set)
	}
	return result{prompt: &action{
		secret: true,
		input: func(row) (string, string) {
			return fmt.Sprintf("Password for %s (at least %d characters).\nLeave it empty to generate a three-word password.", target, minPasswordLength), ""
		},
		run: func(ctx context.Context, _ row, password string) (result, error) {
			if password == "" {
				return applyAccess(ctx, target, apitypes.AccessUpdate{Mode: mode, GeneratePassword: true}, set)
			}
			if len([]rune(password)) < minPasswordLength {
				return result{}, apierr.New("password_too_short", "the password needs at least %d characters", minPasswordLength)
			}
			return result{prompt: &action{
				secret: true,
				input:  func(row) (string, string) { return "Repeat the password for " + target + ":", "" },
				run: func(ctx context.Context, _ row, again string) (result, error) {
					if again != password {
						return result{}, apierr.New("password_mismatch", "the passwords don't match; nothing changed")
					}
					return applyAccess(ctx, target, apitypes.AccessUpdate{Mode: mode, Password: password}, set)
				},
			}}, nil
		},
	}}, nil
}

func applyAccess(ctx context.Context, target string, u apitypes.AccessUpdate, set setAccess) (result, error) {
	r, err := set(ctx, u)
	if err != nil {
		return result{}, err
	}
	res := result{status: fmt.Sprintf("%s: %s.", target, format.AccessLong(&r.Access))}
	if w := format.AccessWarnings(&r.Access); len(w) > 0 {
		res.status += " ⚠ " + strings.Join(w, "; ")
	}
	if r.GeneratedPassword != "" {
		res.revealTitle = "Password for " + target
		res.reveal = r.GeneratedPassword + "\n\nShare it privately; anyone who knows it can view the site."
	}
	return res, nil
}

// accessPrompt is the input of an access action: the current configured mode as the default.
func accessPrompt(target string, current *apitypes.EnvironmentAccess) (string, string) {
	initial := apitypes.AccessInherit
	if current != nil && current.Configured != "" {
		initial = current.Configured
	}
	return fmt.Sprintf("Access for %s: %s\n(inherit follows the default; password prompts for one)", target, strings.Join(apitypes.ConfiguredAccessModes, ", ")), initial
}

// tokenFlow asks for a new token's scopes, its PR binding and description, then creates it.
func tokenFlow(create func(ctx context.Context, req apitypes.TokenCreateRequest) (result, error)) action {
	return action{
		key: "n", help: "new token",
		input: func(row) (string, string) {
			return "Scopes, separated by commas: " + strings.Join(apitypes.TokenScopes, ", "), apitypes.ScopePreviewDeploy
		},
		run: func(_ context.Context, _ row, input string) (result, error) {
			scopes, err := tokenscope.Parse([]string{input})
			if err != nil {
				return result{}, err
			}
			production := tokenscope.HasProduction(scopes)
			return result{prompt: &action{
				input: func(row) (string, string) {
					if production {
						return "", "" // production scopes can't be bound to one preview
					}
					return "Only for pull/merge request number (empty: all previews):", ""
				},
				run: func(_ context.Context, _ row, pr string) (result, error) {
					var preview int64
					if pr = strings.TrimPrefix(strings.TrimSpace(pr), "pr-"); pr != "" {
						n, err := strconv.ParseInt(pr, 10, 64)
						if err != nil {
							return result{}, apierr.New("invalid_preview", "%q is not a pull/merge request number", pr)
						}
						if err := tokenscope.CheckPreview(n, scopes); err != nil {
							return result{}, err
						}
						preview = n
					}
					req := apitypes.TokenCreateRequest{Scopes: scopes, Preview: preview}
					return result{prompt: &action{
						input: func(row) (string, string) { return "Description (shown in the token list):", "" },
						confirm: func(row, string) string {
							if slices.Contains(scopes, apitypes.ScopeProductionDeploy) {
								return "Create a token that can deploy production?\nAnyone holding it can replace the live site."
							}
							return ""
						},
						run: func(ctx context.Context, _ row, desc string) (result, error) {
							req.Description = desc
							return create(ctx, req)
						},
					}}, nil
				},
			}}, nil
		},
	}
}
