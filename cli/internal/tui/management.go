package tui

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/naming"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func (m *model) sessionsScreen() *screen {
	return &screen{
		title: "Sessions", columns: []col{{title: "CLIENT", width: 22, flex: true}, {title: "CREATED", width: 16, drop: 2}, {title: "LAST USED", width: 16}, {title: "EXPIRES", width: 16, drop: 1}},
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ss, err := m.api().Sessions(ctx, opts)
			var rows []row
			for _, s := range ss.Items {
				client := s.Client
				if s.Current {
					client += " (this session)"
				}
				rows = append(rows, row{key: s.ID, data: s, cells: []string{client, format.Date(s.CreatedAt), format.Date(s.LastUsedAt), format.Date(s.ExpiresAt)}})
			}
			return pageOf(ss, rows), err
		},
		actions: []action{
			{key: "d", help: "revoke", needRow: true, confirm: func(r row, _ string) string {
				s, _ := payload[wire.Session](r)
				if s.Current {
					return "Revoke this session?\nYou're using it here: you'll have to log in again."
				}
				return "Revoke " + s.Client + ", signed in " + format.Date(s.CreatedAt) + "?\nIt must log in again."
			}, run: func(ctx context.Context, r row, _ string) (result, error) {
				return result{status: "Session revoked."}, m.api().RevokeSession(ctx, r.key)
			}},
			{key: "D", help: "revoke others", confirm: func(row, string) string { return "Revoke every session except this one?" }, run: func(ctx context.Context, _ row, _ string) (result, error) {
				return result{status: "Other sessions revoked."}, m.api().RevokeOthers(ctx)
			}},
		},
	}
}

func (m *model) impactScreen(u apitypes.User) *screen {
	return &screen{
		title: "Removal impact", columns: []col{{title: "KIND", width: 12}, {title: "NAME", width: 24, flex: true}, {title: "ACTION", width: 16}}, empty: "No affected project tokens or namespaces. All sessions and identities will be removed.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			items, err := m.api().UserImpact(ctx, u.ID, opts)
			var rows []row
			for _, i := range items.Items {
				rows = append(rows, row{key: string(i.Kind) + i.Name, cells: []string{string(i.Kind), i.Name, string(i.Action)}})
			}
			return pageOf(items, rows), err
		},
	}
}

func (m *model) repositoriesScreen() *screen {
	return &screen{
		title: "Repositories", columns: []col{{title: "REPOSITORY", width: 24, flex: true}, {title: "NAMESPACE", width: 20, flex: true, drop: 1}, {title: "REGISTRATION", width: 22}},
		empty: "No repositories found on your linked identities. Use n to register a repository manually.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			items, err := m.api().Repositories(ctx, opts)
			var rows []row
			for _, i := range items.Items {
				rows = append(rows, row{key: i.Repo, links: newLinks(link{"Repository", i.ForgeURL}, link{"Namespace", i.NamespaceURL}), data: i, cells: []string{i.Repo, i.Namespace, format.RegistrationState(i)}})
			}
			return pageOf(items, rows), err
		},
		actions: []action{m.registerAction(), {
			key: "f", help: "filter by forge",
			input: func(row) (string, string) {
				now := m.current().filters
				return "Forge or full namespace (empty for all)", cmp.Or(now.Namespace, now.Forge)
			},
			run: func(_ context.Context, _ row, value string) (result, error) {
				opts := &api.ListOptions{}
				if strings.Contains(value, "/") {
					opts.Namespace = value
				} else {
					opts.Forge = value
				}
				return result{prompt: &action{
					choose: func(row) choices {
						return choices{prompt: "Show", initial: []string{"all"}, options: []option{{"all", "Every repository you can see"}, {"eligible", "Only those you can register"}}}
					},
					run: func(_ context.Context, _ row, show string) (result, error) {
						opts.Eligible = show == "eligible"
						return result{filters: opts}, nil
					},
				}}, nil
			},
		}, {
			key: "e", help: "enable namespace", needRow: true,
			confirm: func(r row, _ string) string {
				repo, _ := payload[wire.Repository](r)
				if !repo.CanEnable {
					return "" // run explains why
				}
				return "Enable " + repo.Namespace + "? This allows CI deployments for repositories in the namespace."
			},
			run: func(ctx context.Context, r row, _ string) (result, error) {
				repo, _ := payload[wire.Repository](r)
				if !repo.CanEnable {
					return result{}, fmt.Errorf("%s can't be enabled here: it already is, or you don't own it on the forge", repo.Namespace)
				}
				return m.enableNamespace(ctx, repo.Namespace)
			},
		}},
	}
}

const repositoryPrompt = "Repository (host/owner/repo)"

func (m *model) registerAction() action {
	return action{
		key: "n", help: "register project", input: func(r row) (string, string) {
			repo, _ := payload[wire.Repository](r)
			return repositoryPrompt, repo.Repo
		},
		run: func(ctx context.Context, _ row, repo string) (result, error) {
			r := &registration{m: m, branch: "main", production: apitypes.AccessInherit, previews: apitypes.AccessInherit}
			return r.setRepo(ctx, repo)
		},
	}
}

// registration holds what was entered for a new project, so that a refusal asks again with it.
type registration struct {
	m                               *model
	repo, name, branch              string
	production, previews            string // access modes, to start from
	productionAccess, previewAccess apitypes.AccessUpdate
}

func (r *registration) askRepo(problem string) (result, error) {
	return promptStep(withProblem(problem, repositoryPrompt), r.repo, r.setRepo)
}

func (r *registration) setRepo(_ context.Context, repo string) (result, error) {
	r.repo = strings.TrimSuffix(strings.Trim(strings.TrimPrefix(repo, "https://"), "/"), ".git")
	if parts := strings.Split(r.repo, "/"); len(parts) < 3 || slices.Contains(parts, "") {
		return r.askRepo("Enter it as <forge host>/<owner>/<repo>, e.g. github.com/acme/docs.")
	}
	return r.askName("", func() (result, error) { return r.askBranch("", r.askProduction) })
}

func (r *registration) askName(problem string, next func() (result, error)) (result, error) {
	return promptStep(withProblem(problem, "Project name (empty for server default)"), r.name, func(_ context.Context, name string) (result, error) {
		r.name = name
		return next()
	})
}

func (r *registration) askBranch(problem string, next func() (result, error)) (result, error) {
	return promptStep(withProblem(problem, "Production branch"), r.branch, func(_ context.Context, branch string) (result, error) {
		r.branch = cmp.Or(branch, "main")
		return next()
	})
}

func (r *registration) askProduction() (result, error) {
	return chooseAccess("production", r.production, r.m.info.DefaultAccess.Production, func(_ context.Context, u apitypes.AccessUpdate) (result, error) {
		r.production, r.productionAccess = u.Mode, u
		return r.askPreviews()
	})
}

func (r *registration) askPreviews() (result, error) {
	return chooseAccess("previews", r.previews, r.m.info.DefaultAccess.Previews, func(_ context.Context, u apitypes.AccessUpdate) (result, error) {
		r.previews, r.previewAccess = u.Mode, u
		return r.confirm("")
	})
}

func (r *registration) confirm(problem string) (result, error) {
	return result{prompt: &action{
		confirm: func(row, string) string {
			site := cmp.Or(r.name, r.defaultNames()[0])
			if domain := r.m.info.BaseDomain; domain != "" {
				site += "." + domain
			}
			mode := func(mode, inherited string) string {
				if mode == apitypes.AccessInherit {
					return inherited + " (server default)"
				}
				return mode
			}
			production, previews := r.m.info.DefaultAccess.Production, r.m.info.DefaultAccess.Previews
			question := fmt.Sprintf("Register %s on %s?\nProposed site %s\nProduction %s, previews %s.", r.repo, r.branch, site,
				mode(r.production, production), mode(r.previews, previews))
			if resolved(r.production, production) == apitypes.AccessPublic || resolved(r.previews, previews) == apitypes.AccessPublic {
				question += "\n⚠ Anyone can read what is public, even if the repository is private."
			}
			return withProblem(problem, question)
		},
		run: func(ctx context.Context, _ row, _ string) (result, error) { return r.create(ctx) },
	}}, nil
}

// resolved is the access that a chosen mode results in.
func resolved(mode, inherited string) string {
	if mode == apitypes.AccessInherit {
		return inherited
	}
	return mode
}

// defaultNames are the names the server tries for a project without one.
func (r *registration) defaultNames() []string {
	host, repo, _ := strings.Cut(r.repo, "/")
	names := slices.DeleteFunc(naming.Defaults(host, repo), naming.IsReserved)
	if len(names) == 0 {
		return []string{""}
	}
	return names
}

// create registers the project. A refusal goes back to the field it is about.
func (r *registration) create(ctx context.Context) (result, error) {
	v, err := r.m.api().CreateProject(ctx, apitypes.ProjectCreateRequest{
		Repo: r.repo, Name: r.name, ProductionBranch: r.branch, ProductionAccess: &r.productionAccess, PreviewAccess: &r.previewAccess,
	})
	again := func() (result, error) { return r.confirm("") }
	if e, ok := apierr.As(err); ok && e.Status < http.StatusInternalServerError {
		switch e.Code {
		case "name_taken":
			if names := r.defaultNames(); r.name == "" {
				r.name = names[len(names)-1] // to start from: the server tried them all
			}
			return r.askName(errText(err), again)
		case "invalid_name":
			return r.askName(errText(err), again)
		case "invalid_branch":
			return r.askBranch(errText(err), again)
		}
		return r.askRepo(errText(err))
	}
	if err != nil {
		return r.confirm(errText(err))
	}
	forges, _ := r.m.api().Forges(ctx) // optional: without it the guide is the generic one
	var kind string
	for _, f := range forges {
		if strings.HasPrefix(r.repo, f.Host+"/") {
			kind = f.Type
		}
	}
	res := result{status: "Registered " + v.Name + ". Deploy from CI to activate " + v.URL, revealTitle: "Save these passwords now"}
	var passwords []string
	if v.ProductionPassword != "" {
		passwords = append(passwords, "Production: "+v.ProductionPassword)
	}
	if v.PreviewPassword != "" {
		passwords = append(passwords, "Previews: "+v.PreviewPassword)
	}
	if len(passwords) == 0 {
		res.revealTitle, res.guide = "Set up CI", true
	} else {
		passwords = append(passwords, "", "")
	}
	for _, w := range format.AccessWarnings(v.ProductionAccess, v.PreviewAccess) {
		res.reveal += "⚠ " + w + "\n\n"
	}
	res.reveal += strings.Join(passwords, "\n") + registrationGuide(kind, r.m.api().Server())
	return res, nil
}

// promptStep asks for one value and continues with it.
func promptStep(label, initial string, next func(context.Context, string) (result, error)) (result, error) {
	return result{prompt: &action{
		input: func(row) (string, string) { return label, initial },
		run:   func(ctx context.Context, _ row, input string) (result, error) { return next(ctx, input) },
	}}, nil
}

// withProblem puts why a question is asked again above it.
func withProblem(problem, question string) string {
	if problem == "" {
		return question
	}
	return sErr.Render(problem) + "\n\n" + question
}

// deploySnippet is the deploy step to start from; docs/guides/ci.md has complete workflows. The dashboard
// shows the same ones (web/projects/management/src/features/ci-snippets.ts).
func deploySnippet(kind, server string) string {
	switch kind {
	case "github":
		return `permissions:
  id-token: write
  contents: read
steps:
  # Check out and build first
  - uses: forge-pages/action@v0
    with:
      server: ` + server + `
      dir: dist`
	case "gitlab":
		return `include:
  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.7.0
    inputs:
      server: ` + server + `
      dir: dist
      build_job: build`
	case "forgejo", "gitea":
		return `# Mirror the deploy action to your forge and store a project token as a secret
- uses: https://forge.example/org/forge-pages-action@v0
  with:
    server: ` + server + `
    dir: dist
    token: ${{ secrets.FORGE_PAGES_TOKEN }}`
	default:
		return `# Store a project token as the secret FORGE_PAGES_TOKEN
export FORGE_PAGES_SERVER=` + server + `
forge-pages deploy ./dist --production`
	}
}

func registrationGuide(kind, server string) string {
	return "Deploy from CI:\n\n" + deploySnippet(kind, server) +
		"\n\nFor a single-page app, add `spa: true` to forge-pages.yml.\nComplete workflows are in docs/guides/ci.md."
}
