package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func (m *model) sessionsScreen() *screen {
	return &screen{
		title: "Sessions", columns: []col{{title: "CLIENT", width: 22, flex: true}, {title: "CREATED", width: 16}, {title: "LAST USED", width: 16}, {title: "EXPIRES", width: 16}},
		load: func(ctx context.Context) ([]row, error) {
			ss, err := m.api().Sessions(ctx)
			var rows []row
			for _, s := range ss {
				client := s.Client
				if s.Current {
					client += " (this session)"
				}
				rows = append(rows, row{key: s.Id, data: s, cells: []string{client, format.Date(s.CreatedAt), format.Date(s.LastUsedAt), format.Date(s.ExpiresAt)}})
			}
			return rows, err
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
		load: func(ctx context.Context) ([]row, error) {
			items, err := m.api().UserImpact(ctx, u.ID)
			var rows []row
			for _, i := range items {
				rows = append(rows, row{key: i.Kind + i.Name, cells: []string{i.Kind, i.Name, i.Action}})
			}
			return rows, err
		},
	}
}

func (m *model) repositoriesScreen() *screen {
	return &screen{
		title: "Repositories", columns: []col{{title: "REPOSITORY", width: 24, flex: true}, {title: "NAMESPACE", width: 20, flex: true}, {title: "REGISTRATION", width: 22}},
		empty: "No repositories found on your linked identities. Use n to register a repository manually.",
		load: func(ctx context.Context) ([]row, error) {
			items, err := m.api().Repositories(ctx)
			var rows []row
			for _, i := range items {
				rows = append(rows, row{key: i.Repo, data: i, cells: []string{i.Repo, i.Namespace, format.RegistrationState(i)}})
			}
			return rows, err
		},
		actions: []action{m.registerAction(), {
			key: "f", help: "filter by forge",
			input: func(row) (string, string) { return "Forge or full namespace (empty for all)", "" },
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

func (m *model) registerAction() action {
	return action{
		key: "n", help: "register project", input: func(r row) (string, string) {
			repo, _ := payload[wire.Repository](r)
			return "Repository (host/owner/repo)", repo.Repo
		},
		run: func(ctx context.Context, _ row, repo string) (result, error) {
			info, _ := m.api().ServerInfo(ctx)
			forges, _ := m.api().Forges(ctx)
			host, _, _ := strings.Cut(repo, "/")
			var kind string
			for _, f := range forges {
				if f.Host == host {
					kind = f.Type
					break
				}
			}
			req := apitypes.ProjectCreateRequest{Repo: repo}
			return promptStep("Project name (empty for server default)", "", func(name string) (result, error) {
				req.Name = name
				return promptStep("Production branch", "main", func(branch string) (result, error) {
					req.ProductionBranch = branch
					return chooseAccess("production", apitypes.AccessInherit, func(_ context.Context, prod apitypes.AccessUpdate) (result, error) {
						req.ProductionAccess = &prod
						return chooseAccess("previews", apitypes.AccessInherit, func(_ context.Context, pre apitypes.AccessUpdate) (result, error) {
							req.PreviewAccess = &pre
							return m.confirmRegistration(req, info.BaseDomain, kind)
						})
					})
				})
			})
		},
	}
}

func promptStep(label, initial string, next func(string) (result, error)) (result, error) {
	return result{prompt: &action{input: func(row) (string, string) { return label, initial }, run: func(_ context.Context, _ row, input string) (result, error) { return next(input) }}}, nil
}

func (m *model) confirmRegistration(req apitypes.ProjectCreateRequest, domain, kind string) (result, error) {
	return result{prompt: &action{
		confirm: func(row, string) string {
			name := req.Name
			if name == "" {
				parts := strings.Split(req.Repo, "/")
				name = parts[len(parts)-1]
			}
			if domain != "" {
				name += "." + domain
			}
			return fmt.Sprintf("Register %s on %s?\nProposed site %s\nProduction %s, previews %s.", req.Repo, req.ProductionBranch, name, req.ProductionAccess.Mode, req.PreviewAccess.Mode)
		},
		run: func(ctx context.Context, _ row, _ string) (result, error) {
			v, err := m.api().CreateProject(ctx, req)
			if e, ok := apierr.As(err); ok && e.Code == "name_taken" {
				parts := strings.Split(req.Repo, "/")
				suggestion := ""
				if len(parts) >= 3 {
					suggestion = parts[len(parts)-1] + "-" + parts[len(parts)-2]
				}
				return promptStep("Name taken. Choose another project name", suggestion, func(value string) (result, error) { req.Name = value; return m.confirmRegistration(req, domain, kind) })
			}
			if err != nil {
				return result{}, err
			}
			res := result{status: "Registered " + v.Name + ". Deploy from CI to activate " + v.URL, revealTitle: "Save these passwords now"}
			if v.ProductionPassword != "" {
				res.reveal = "Production: " + v.ProductionPassword
			}
			if v.PreviewPassword != "" {
				res.reveal += "\nPreviews: " + v.PreviewPassword
			}
			if res.reveal == "" {
				res.revealTitle, res.guide = "Set up CI", true
			} else {
				res.reveal += "\n\n"
			}
			res.reveal += registrationGuide(kind, m.api().Server())
			return res, nil
		},
	}}, nil
}

func registrationGuide(kind, server string) string {
	var snippet string
	switch kind {
	case "github":
		snippet = "GitHub Actions (grant id-token: write)\n- uses: forge-pages/action@v0\n  with:\n    server: " + server + "\n    dir: dist"
	case "forgejo", "gitea":
		snippet = "Mirror the deploy action and store a project token in CI.\n- uses: https://forge.example/org/forge-pages-action@v0\n  with:\n    server: " + server + "\n    dir: dist\n    token: ${{ secrets.FORGE_PAGES_TOKEN }}"
	case "gitlab":
		snippet = "GitLab CI (adjust the component path)\ninclude:\n  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.5.0\n    inputs:\n      server: " + server + "\n      dir: dist\n      build_job: build"
	default:
		snippet = "Store FORGE_PAGES_TOKEN in CI secrets.\nexport FORGE_PAGES_SERVER=" + server + "\nforge-pages deploy ./dist --production"
	}
	return snippet + "\n\nFor a single-page app, add `spa: true` to forge-pages.yml.\nComplete workflows are in docs/guides/ci.md."
}
