package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/cli/internal/api"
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
	inherited   string // effective mode after choosing inherit
	overrides   int    // previews that keep their own access
	repoPrivate bool
	set         setAccess
}

// productionTarget loads production's access.
func (m *model) productionTarget(ctx context.Context, project string) (accessTarget, error) {
	a, err := m.api().Access(ctx, project)
	return accessTarget{
		name: "Production of " + project, current: a.Production, inherited: m.info.DefaultAccess.Production, repoPrivate: a.RepoPrivate != nil && *a.RepoPrivate,
		set: func(ctx context.Context, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
			return m.api().SetProductionAccess(ctx, project, u)
		},
	}, err
}

// previewsTarget loads the access previews inherit.
func (m *model) previewsTarget(ctx context.Context, project string) (accessTarget, error) {
	a, err := m.api().Access(ctx, project)
	return accessTarget{
		name: "Previews of " + project, current: a.Previews, inherited: m.info.DefaultAccess.Previews, overrides: a.OverrideCount, repoPrivate: a.RepoPrivate != nil && *a.RepoPrivate,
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
	return chooseAccess(t.name, cmp.Or(t.current.Configured, apitypes.AccessInherit), t.inherited, func(_ context.Context, u apitypes.AccessUpdate) (result, error) {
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
		lines = append(lines, accessHint(mode, t.inherited)+".")
	}
	if t.repoPrivate && (mode == apitypes.AccessPublic || mode == apitypes.AccessInherit && t.inherited == apitypes.AccessPublic) {
		lines = append(lines, "⚠ Its repository is private: this publishes the built site.")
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

// accessHint says who can view a site with an access mode; inherited is what inherit resolves to.
func accessHint(mode, inherited string) string {
	switch mode {
	case apitypes.AccessPublic:
		return "Anyone can view it"
	case apitypes.AccessPrivate:
		return "Only people the repository is shared with"
	case apitypes.AccessPassword:
		return "Anyone who knows the password"
	default:
		return "Follows the default, now " + cmp.Or(inherited, "unknown")
	}
}

// chooseAccess asks for a mode, then for password mode the password (empty: the server generates
// one) and its repetition. target names the environment, inherited what inherit resolves to.
func chooseAccess(target, configured, inherited string, next accessStep) (result, error) {
	return result{prompt: &action{
		choose: func(row) choices {
			c := choices{prompt: "Access for " + target, initial: []string{configured}}
			for _, mode := range apitypes.ConfiguredAccessModes {
				o := option{value: mode, hint: accessHint(mode, inherited)}
				if mode == apitypes.AccessPassword && configured == mode {
					o.hint = "Set a new password"
				}
				c.options = append(c.options, o)
			}
			return c
		},
		run: func(ctx context.Context, _ row, mode string) (result, error) {
			if mode == apitypes.AccessPassword {
				return choosePassword(target, "", next)
			}
			return next(ctx, apitypes.AccessUpdate{Mode: mode})
		},
	}}, nil
}

// choosePassword asks for a password twice. problem is why it asks again.
func choosePassword(target, problem string, next accessStep) (result, error) {
	return result{prompt: &action{
		secret: true,
		input: func(row) (string, string) {
			return withProblem(problem, fmt.Sprintf("Password for %s (at least %d characters).\nLeave it empty to generate a three-word password.", target, apitypes.MinPasswordLength)), ""
		},
		run: func(ctx context.Context, _ row, password string) (result, error) {
			if password == "" {
				return next(ctx, apitypes.AccessUpdate{Mode: apitypes.AccessPassword, GeneratePassword: true})
			}
			if e := apitypes.CheckPasswordLength(password); e != nil {
				return choosePassword(target, errText(e), next)
			}
			return result{prompt: &action{
				secret: true,
				input:  func(row) (string, string) { return "Repeat the password for " + target + ":", "" },
				run: func(ctx context.Context, _ row, again string) (result, error) {
					if again != password {
						return choosePassword(target, "The passwords don't match.", next)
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

// tokenFlow asks for a new token's scopes, its PR binding, expiry and description, then creates it.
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
			f := &tokenForm{req: apitypes.TokenCreateRequest{Scopes: scopes, Expires: api.DefaultTokenExpiry}, create: create}
			if apitypes.HasProductionScope(scopes) {
				return f.askExpiry("") // production scopes can't be bound to one preview
			}
			return f.askPreview("", "")
		},
	}
}

// tokenForm holds a new token's settings while its dialogs ask for them.
type tokenForm struct {
	req    apitypes.TokenCreateRequest
	create func(ctx context.Context, req apitypes.TokenCreateRequest) (result, error)
}

func (f *tokenForm) askPreview(problem, typed string) (result, error) {
	return promptStep(withProblem(problem, "Only for pull/merge request number (empty: all previews):"), typed, func(_ context.Context, pr string) (result, error) {
		if pr != "" {
			n, err := parsePreview(pr)
			if err != nil {
				return f.askPreview(errText(err), pr)
			}
			f.req.Preview = n
		}
		return f.askExpiry("")
	})
}

func (f *tokenForm) askExpiry(problem string) (result, error) {
	return promptStep(withProblem(problem, "Expires after (e.g. 90d, or never):"), f.req.Expires, func(_ context.Context, expires string) (result, error) {
		f.req.Expires = cmp.Or(expires, api.DefaultTokenExpiry)
		return f.askDescription()
	})
}

func (f *tokenForm) askDescription() (result, error) {
	return result{prompt: &action{
		input: func(row) (string, string) { return "Description (shown in the token list):", f.req.Description },
		confirm: func(row, string) string {
			if slices.Contains(f.req.Scopes, apitypes.ScopeProductionDeploy) {
				return "Create a token that can deploy production?\nAnyone holding it can replace the site."
			}
			return ""
		},
		run: func(ctx context.Context, _ row, desc string) (result, error) {
			f.req.Description = desc
			res, err := f.create(ctx, f.req)
			if e, ok := apierr.As(err); ok && e.Code == "invalid_expiry" {
				return f.askExpiry(errText(err))
			}
			return res, err
		},
	}}, nil
}

// parsePreview reads a pull/merge request number as people write it: 42 or pr-42.
func parsePreview(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(s), "pr-"), 10, 64)
	if err != nil {
		return 0, apierr.New("invalid_preview", "%q is not a pull/merge request number", s)
	}
	if !apitypes.ValidPreviewNumber(n) {
		return 0, apierr.New("invalid_preview", "the number must be positive and at most %d", apitypes.MaxPreviewNumber)
	}
	return n, nil
}
