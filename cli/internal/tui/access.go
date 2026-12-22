package tui

import (
	"cmp"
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

// setAccess changes one environment's access and reports what it became.
type setAccess func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error)

// accessStep continues a dialog chain with the access that was chosen.
type accessStep func(ctx context.Context, u apitypes.AccessUpdate) (result, error)

// accessTarget is an environment whose access can be changed, with the state the dialogs explain.
type accessTarget struct {
	name        string // "Production of docs"
	current     apitypes.EnvironmentAccess
	inherited   string // effective mode after choosing inherit; empty when it isn't known
	overrides   int    // previews that keep their own access
	repoPrivate bool
	set         setAccess
}

// productionTarget loads production's access.
func (m *model) productionTarget(ctx context.Context, project string) (accessTarget, error) {
	a, err := m.api().Access(ctx, project)
	return accessTarget{
		name: "Production of " + project, current: a.Production, repoPrivate: a.RepoPrivate != nil && *a.RepoPrivate,
		set: func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
			return m.api().SetProductionAccess(ctx, project, u)
		},
	}, err
}

// previewsTarget loads the access previews inherit.
func (m *model) previewsTarget(ctx context.Context, project string) (accessTarget, error) {
	a, err := m.api().Access(ctx, project)
	return accessTarget{
		name: "Previews of " + project, current: a.Previews, overrides: a.OverrideCount, repoPrivate: a.RepoPrivate != nil && *a.RepoPrivate,
		set: func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
			return m.api().SetPreviewDefaultAccess(ctx, project, u)
		},
	}, err
}

// previewTarget loads one preview's access, also before its first deploy.
func (m *model) previewTarget(ctx context.Context, project string, n int64) (accessTarget, error) {
	p, err := m.api().PreviewAccess(ctx, project, n)
	if err != nil {
		return accessTarget{}, err
	}
	a, err := m.api().Access(ctx, project)
	if err != nil {
		return accessTarget{}, err
	}
	return accessTarget{
		name: format.PreviewName(n) + " of " + project, current: p.EnvironmentAccess, inherited: a.Previews.Effective,
		repoPrivate: a.RepoPrivate != nil && *a.RepoPrivate,
		set: func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
			return m.api().SetPreviewAccess(ctx, project, n, u)
		},
	}, nil
}

// changeAccess is the dialog chain for one environment: mode, password, then a confirmation that
// says what changes (spec 12.4).
func changeAccess(t accessTarget) (result, error) {
	return chooseAccess(t.name, cmp.Or(t.current.Configured, apitypes.AccessInherit), func(_ context.Context, u apitypes.AccessUpdate) (result, error) {
		if u.Mode == cmp.Or(t.current.Configured, apitypes.AccessInherit) && u.Mode != apitypes.AccessPassword {
			return result{status: "Unchanged."}, nil
		}
		return result{prompt: &action{
			confirm: func(row, string) string { return t.consequences(u.Mode) },
			run:     func(ctx context.Context, _ row, _ string) (result, error) { return t.apply(ctx, u) },
		}}, nil
	})
}

// consequences is the question asked before an environment's access changes to mode.
func (t accessTarget) consequences(mode string) string {
	from, to := t.current.Effective, mode
	if mode == apitypes.AccessInherit {
		to = strings.TrimSpace("inherit " + t.inherited)
	}
	lines := []string{t.name, "", "  " + cmp.Or(from, "unknown") + " → " + to, ""}
	if mode == apitypes.AccessPassword && from == apitypes.AccessPassword {
		lines[2] = "  new password"
		lines = append(lines, "The current password stops working.")
	} else {
		lines = append(lines, accessHint(mode)+".")
	}
	if t.repoPrivate && (mode == apitypes.AccessPublic || mode == apitypes.AccessInherit && t.inherited != apitypes.AccessPrivate) {
		if mode == apitypes.AccessPublic || t.inherited == apitypes.AccessPublic {
			lines = append(lines, "⚠ Its repository is private: this publishes the built site.")
		} else {
			lines = append(lines, "⚠ Its repository is private: check that the inherited access is, too.")
		}
	}
	if t.overrides > 0 {
		lines = append(lines, fmt.Sprintf("Previews with their own access keep it (%d).", t.overrides))
	}
	return strings.Join(append(lines, "", "Change it?"), "\n")
}

func (t accessTarget) apply(ctx context.Context, u apitypes.AccessUpdate) (result, error) {
	r, err := t.set(ctx, u)
	if err != nil {
		return result{}, err
	}
	res := result{status: fmt.Sprintf("%s: %s.", t.name, format.AccessLong(&r.Access))}
	if w := format.AccessWarnings(&r.Access); len(w) > 0 {
		res.status += " ⚠ " + strings.Join(w, "; ")
	}
	if r.GeneratedPassword != "" {
		res.revealTitle = "Password for " + t.name
		res.reveal = r.GeneratedPassword + "\n\nShare it privately; anyone who knows it can view the site."
	}
	return res, nil
}

// accessHint says who can view a site with an access mode.
func accessHint(mode string) string {
	switch mode {
	case apitypes.AccessPublic:
		return "Anyone can view it"
	case apitypes.AccessPrivate:
		return "Only people the repository is shared with"
	case apitypes.AccessPassword:
		return "Anyone who knows the password"
	default:
		return "Follows the default"
	}
}

// chooseAccess asks for a mode, then for password mode the password (empty: the server generates
// one) and its repetition. target names the environment.
func chooseAccess(target, configured string, next accessStep) (result, error) {
	return result{prompt: &action{
		choose: func(row) choices {
			c := choices{prompt: "Access for " + target, initial: []string{configured}}
			for _, mode := range apitypes.ConfiguredAccessModes {
				o := option{value: mode, hint: accessHint(mode)}
				if mode == apitypes.AccessPassword && configured == mode {
					o.hint = "Set a new password"
				}
				c.options = append(c.options, o)
			}
			return c
		},
		run: func(ctx context.Context, _ row, mode string) (result, error) {
			if mode == apitypes.AccessPassword {
				return choosePassword(target, next)
			}
			return next(ctx, apitypes.AccessUpdate{Mode: mode})
		},
	}}, nil
}

func choosePassword(target string, next accessStep) (result, error) {
	return result{prompt: &action{
		secret: true,
		input: func(row) (string, string) {
			return fmt.Sprintf("Password for %s (at least %d characters).\nLeave it empty to generate a three-word password.", target, apitypes.MinPasswordLength), ""
		},
		run: func(ctx context.Context, _ row, password string) (result, error) {
			if password == "" {
				return next(ctx, apitypes.AccessUpdate{Mode: apitypes.AccessPassword, GeneratePassword: true})
			}
			if e := apitypes.CheckPasswordLength(password); e != nil {
				return result{}, e
			}
			return result{prompt: &action{
				secret: true,
				input:  func(row) (string, string) { return "Repeat the password for " + target + ":", "" },
				run: func(ctx context.Context, _ row, again string) (result, error) {
					if again != password {
						return result{}, apierr.New("password_mismatch", "the passwords don't match; nothing changed")
					}
					return next(ctx, apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: password})
				},
			}}, nil
		},
	}}, nil
}

// scopeHints say what a job needs each token scope for.
var scopeHints = map[string]string{
	apitypes.ScopePreviewRead:      "View protected previews",
	apitypes.ScopePreviewDeploy:    "Deploy and delete previews",
	apitypes.ScopeProductionRead:   "View protected production",
	apitypes.ScopeProductionDeploy: "Deploy production",
}

// tokenFlow asks for a new token's scopes, its PR binding and description, then creates it.
func tokenFlow(create func(ctx context.Context, req apitypes.TokenCreateRequest) (result, error)) action {
	return action{
		key: "n", help: "new token",
		choose: func(row) choices {
			c := choices{prompt: "What may the token do?", many: true, initial: apitypes.DefaultTokenScopes}
			for _, scope := range apitypes.TokenScopes {
				c.options = append(c.options, option{value: scope, hint: scopeHints[scope]})
			}
			return c
		},
		run: func(_ context.Context, _ row, input string) (result, error) {
			scopes, err := tokenscope.Parse([]string{input})
			if err != nil {
				return result{}, err
			}
			production := apitypes.HasProductionScope(scopes)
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
								return "Create a token that can deploy production?\nAnyone holding it can replace the site."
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
