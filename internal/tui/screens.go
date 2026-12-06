package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func projectPath(name string) string { return "/api/v1/projects/" + url.PathEscape(name) }

func date(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func datep(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return date(*t)
}

func short(sha string) string {
	if sha == "" {
		return "-"
	}
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func (m *model) do(ctx context.Context, method, path string, in, out any) error {
	return m.opts.Client.Do(ctx, method, path, in, out)
}

func (m *model) isAdmin() bool { return m.me.Account.Role == "admin" }

func (m *model) rootGroup() *group {
	screens := []*screen{m.projectsScreen(), m.namespacesScreen()}
	if m.isAdmin() {
		screens = append(screens, m.invitesScreen(), m.usersScreen())
	}
	return newGroup("git-pages", screens...)
}

// ---- projects ----

type projectInfo struct {
	Name             string `json:"name"`
	Forge            string `json:"forge"`
	Repo             string `json:"repo"`
	ProductionBranch string `json:"production_branch"`
	URL              string `json:"url"`
	ActiveDeployment *int64 `json:"active_deployment"`
	Previews         int    `json:"previews"`
	Permission       string `json:"permission"`
	Domain           *struct {
		Domain    string `json:"domain"`
		Verified  bool   `json:"verified"`
		LastError string `json:"last_error"`
	} `json:"domain"`
	CreatedAt time.Time `json:"created_at"`
}

func (m *model) projectsScreen() *screen {
	return &screen{
		title: "Projects",
		columns: []col{
			{title: "NAME", width: 18, flex: true},
			{title: "REPOSITORY", width: 24, flex: true},
			{title: "BRANCH", width: 10},
			{title: "PREVIEWS", width: 8},
			{title: "ACCESS", width: 6},
			{title: "URL", width: 24, flex: true},
		},
		empty: "No projects you can read. Projects appear after a repository's first deploy.",
		load: func(ctx context.Context) ([]row, error) {
			var ps []projectInfo
			if err := m.do(ctx, http.MethodGet, "/api/v1/projects", nil, &ps); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(ps))
			for _, p := range ps {
				rows = append(rows, row{key: p.Name, url: p.URL, cells: []string{
					p.Name, p.Forge + "/" + p.Repo, p.ProductionBranch, strconv.Itoa(p.Previews), p.Permission, p.URL,
				}})
			}
			return rows, nil
		},
		enter: func(r row) *group { return m.projectGroup(r.key) },
	}
}

func (m *model) projectGroup(name string) *group {
	return newGroup(name,
		m.overviewScreen(name), m.deploymentsScreen(name), m.previewsScreen(name), m.tokensScreen(name), m.domainScreen(name))
}

func (m *model) overviewScreen(name string) *screen {
	var branch string // the production branch as last loaded, the input's initial value
	return &screen{
		title:   "Overview",
		columns: []col{{title: "FIELD", width: 18}, {title: "VALUE", width: 30, flex: true}},
		load: func(ctx context.Context) ([]row, error) {
			var p projectInfo
			if err := m.do(ctx, http.MethodGet, projectPath(name), nil, &p); err != nil {
				return nil, err
			}
			branch = p.ProductionBranch
			active := "- (no production deploy yet)"
			if p.ActiveDeployment != nil {
				active = strconv.FormatInt(*p.ActiveDeployment, 10)
			}
			domain := "-"
			if p.Domain != nil {
				domain = p.Domain.Domain + " (verified)"
				if !p.Domain.Verified {
					domain = p.Domain.Domain + " (not verified: " + p.Domain.LastError + ")"
				}
			}
			kv := [][2]string{
				{"Name", p.Name},
				{"Repository", p.Forge + "/" + p.Repo},
				{"URL", p.URL},
				{"Production branch", p.ProductionBranch},
				{"Active deployment", active},
				{"Previews", strconv.Itoa(p.Previews)},
				{"Custom domain", domain},
				{"Your access", p.Permission},
				{"Created", date(p.CreatedAt)},
			}
			rows := make([]row, len(kv))
			for i, f := range kv {
				rows[i] = row{key: f[0], url: p.URL, cells: []string{f[0], f[1]}}
			}
			return rows, nil
		},
		actions: []action{
			{
				key: "b", help: "production branch",
				input: func(row) (string, string) {
					return "Production branch for " + name + " (repository admins only):", branch
				},
				run: func(ctx context.Context, _ row, input string) (result, error) {
					if input == "" || input == branch {
						return result{status: "Unchanged."}, nil
					}
					var p projectInfo
					if err := m.do(ctx, http.MethodPatch, projectPath(name), map[string]string{"production_branch": input}, &p); err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Production branch of %s is now %q.", p.Name, p.ProductionBranch)}, nil
				},
			},
			{
				key: "D", help: "delete project",
				confirm: func(row, string) string {
					return fmt.Sprintf("Delete project %s with all its deployments, previews and deploy tokens?\nThe site stops serving immediately.", name)
				},
				run: func(ctx context.Context, _ row, _ string) (result, error) {
					if err := m.do(ctx, http.MethodDelete, projectPath(name), nil, nil); err != nil {
						return result{}, err
					}
					return result{status: "Deleted " + name + ".", pop: true}, nil
				},
			},
		},
	}
}

func (m *model) deploymentsScreen(name string) *screen {
	return &screen{
		title: "Deployments",
		columns: []col{
			{title: "ID", width: 6},
			{title: "ENVIRONMENT", width: 11},
			{title: "STATUS", width: 8},
			{title: "COMMIT", width: 10},
			{title: "FILES", width: 6},
			{title: "SIZE", width: 9},
			{title: "CREATED", width: 16, flex: true},
		},
		empty: "No deployments retained.",
		load: func(ctx context.Context) ([]row, error) {
			var ds []struct {
				ID          int64     `json:"id"`
				Environment string    `json:"environment"`
				Status      string    `json:"status"`
				CommitSHA   string    `json:"commit_sha"`
				Files       int64     `json:"files"`
				Bytes       int64     `json:"bytes"`
				CreatedAt   time.Time `json:"created_at"`
			}
			if err := m.do(ctx, http.MethodGet, projectPath(name)+"/deployments", nil, &ds); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(ds))
			for _, d := range ds {
				rows = append(rows, row{key: strconv.FormatInt(d.ID, 10), cells: []string{
					strconv.FormatInt(d.ID, 10), d.Environment, d.Status, short(d.CommitSHA),
					strconv.FormatInt(d.Files, 10), humanBytes(d.Bytes), date(d.CreatedAt),
				}})
			}
			return rows, nil
		},
		actions: []action{{
			key: "R", help: "make live (rollback)", needRow: true,
			confirm: func(r row, _ string) string {
				if r.cells[1] != "production" {
					return ""
				}
				return fmt.Sprintf("Serve deployment %s as production of %s?", r.key, name)
			},
			run: func(ctx context.Context, r row, _ string) (result, error) {
				if r.cells[1] != "production" {
					return result{}, fmt.Errorf("only production deployments can be made live")
				}
				id, _ := strconv.ParseInt(r.key, 10, 64)
				if err := m.do(ctx, http.MethodPost, projectPath(name)+"/rollback", map[string]int64{"deployment_id": id}, nil); err != nil {
					return result{}, err
				}
				return result{status: fmt.Sprintf("Production of %s now serves deployment %d.", name, id)}, nil
			},
		}},
	}
}

func (m *model) previewsScreen(name string) *screen {
	return &screen{
		title:   "Previews",
		columns: []col{{title: "PREVIEW", width: 8}, {title: "URL", width: 30, flex: true}, {title: "UPDATED", width: 16}, {title: "EXPIRES", width: 16}},
		empty:   "No previews. Pull/merge requests get one when their pipeline deploys.",
		load: func(ctx context.Context) ([]row, error) {
			var ps []struct {
				Number    int64     `json:"number"`
				URL       string    `json:"url"`
				UpdatedAt time.Time `json:"updated_at"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := m.do(ctx, http.MethodGet, projectPath(name)+"/previews", nil, &ps); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(ps))
			for _, p := range ps {
				rows = append(rows, row{key: strconv.FormatInt(p.Number, 10), url: p.URL, cells: []string{
					fmt.Sprintf("pr-%d", p.Number), p.URL, date(p.UpdatedAt), date(p.ExpiresAt),
				}})
			}
			return rows, nil
		},
		actions: []action{{
			key: "d", help: "delete preview", needRow: true,
			confirm: func(r row, _ string) string { return fmt.Sprintf("Delete preview pr-%s of %s?", r.key, name) },
			run: func(ctx context.Context, r row, _ string) (result, error) {
				if err := m.do(ctx, http.MethodDelete, projectPath(name)+"/previews/"+r.key, nil, nil); err != nil {
					return result{}, err
				}
				return result{status: fmt.Sprintf("Deleted preview pr-%s.", r.key)}, nil
			},
		}},
	}
}

func (m *model) tokensScreen(name string) *screen {
	create := func(prod bool) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, _ row, desc string) (result, error) {
			var out struct {
				ID    int64  `json:"id"`
				Repo  string `json:"repo"`
				Token string `json:"token"`
			}
			body := map[string]any{"allow_production": prod, "expires": "365d", "description": desc}
			if err := m.do(ctx, http.MethodPost, projectPath(name)+"/tokens", body, &out); err != nil {
				return result{}, err
			}
			scope := "previews only"
			if prod {
				scope = "previews and production"
			}
			return result{
				status:      fmt.Sprintf("Created deploy token %d.", out.ID),
				revealTitle: fmt.Sprintf("Deploy token %d for %s (%s, 365 days)", out.ID, out.Repo, scope),
				reveal:      out.Token + "\n\nUse it as GIT_PAGES_TOKEN in CI.",
			}, nil
		}
	}
	descInput := func(row) (string, string) { return "Description (shown in the token list):", "" }
	return &screen{
		title: "Tokens",
		columns: []col{
			{title: "ID", width: 5},
			{title: "SCOPE", width: 19},
			{title: "DESCRIPTION", width: 14, flex: true},
			{title: "CREATED", width: 16},
			{title: "EXPIRES", width: 16},
			{title: "LAST USED", width: 16},
		},
		empty: "No deploy tokens. CI with identity tokens (GitHub, GitLab, Forgejo) doesn't need any.",
		load: func(ctx context.Context) ([]row, error) {
			var ts []struct {
				ID              int64      `json:"id"`
				AllowProduction bool       `json:"allow_production"`
				Description     string     `json:"description"`
				CreatedAt       time.Time  `json:"created_at"`
				ExpiresAt       *time.Time `json:"expires_at"`
				LastUsedAt      *time.Time `json:"last_used_at"`
			}
			if err := m.do(ctx, http.MethodGet, projectPath(name)+"/tokens", nil, &ts); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(ts))
			for _, t := range ts {
				scope := "previews"
				if t.AllowProduction {
					scope = "previews+production"
				}
				rows = append(rows, row{key: strconv.FormatInt(t.ID, 10), cells: []string{
					strconv.FormatInt(t.ID, 10), scope, t.Description, date(t.CreatedAt), datep(t.ExpiresAt), datep(t.LastUsedAt),
				}})
			}
			return rows, nil
		},
		actions: []action{
			{key: "n", help: "new (previews)", input: descInput, run: create(false)},
			{
				key: "N", help: "new (incl. production)", input: descInput, run: create(true),
				confirm: func(row, string) string {
					return "Create a token that can also deploy production?\nAnyone holding it can replace the live site."
				},
			},
			{
				key: "d", help: "revoke", needRow: true,
				confirm: func(r row, _ string) string { return fmt.Sprintf("Revoke deploy token %s?", r.key) },
				run: func(ctx context.Context, r row, _ string) (result, error) {
					if err := m.do(ctx, http.MethodDelete, "/api/v1/tokens/"+r.key, nil, nil); err != nil {
						return result{}, err
					}
					return result{status: "Revoked deploy token " + r.key + "."}, nil
				},
			},
		},
	}
}

func (m *model) domainScreen(name string) *screen {
	load := func(ctx context.Context, method, path string) ([]row, error) {
		var out struct {
			Domain *struct {
				Domain      string `json:"domain"`
				Verified    bool   `json:"verified"`
				LastError   string `json:"last_error"`
				CNAMETarget string `json:"cname_target"`
				TXTRecord   string `json:"txt_record"`
				TXTValue    string `json:"txt_value"`
			} `json:"domain"`
		}
		if err := m.do(ctx, method, path, nil, &out); err != nil {
			return nil, err
		}
		d := out.Domain
		if d == nil {
			return nil, nil
		}
		status := "verified"
		if !d.Verified {
			status = "not verified"
		}
		kv := [][2]string{{"Domain", d.Domain}, {"Status", status}}
		if !d.Verified {
			kv = append(kv,
				[2]string{"Last error", d.LastError},
				[2]string{"Option 1: CNAME", d.Domain + " → " + d.CNAMETarget},
				[2]string{"Option 2: TXT", d.TXTRecord + " = " + strconv.Quote(d.TXTValue)},
				[2]string{"  plus A/AAAA", d.Domain + " → this server"})
		}
		rows := make([]row, len(kv))
		for i, f := range kv {
			rows[i] = row{key: f[0], url: "https://" + d.Domain, cells: []string{f[0], f[1]}}
		}
		return rows, nil
	}
	return &screen{
		title:   "Domain",
		columns: []col{{title: "FIELD", width: 16}, {title: "VALUE", width: 30, flex: true}},
		empty:   "No custom domain. Set `domain:` in git-pages.yml and deploy production.",
		load: func(ctx context.Context) ([]row, error) {
			return load(ctx, http.MethodGet, projectPath(name)+"/domain")
		},
		actions: []action{{
			key: "c", help: "check DNS now",
			run: func(ctx context.Context, _ row, _ string) (result, error) {
				rows, err := load(ctx, http.MethodPost, projectPath(name)+"/domain/recheck")
				if err != nil {
					return result{}, err
				}
				if len(rows) > 1 && rows[1].cells[1] == "verified" {
					return result{status: "Domain verified."}, nil
				}
				return result{status: "Checked DNS: not verified yet."}, nil
			},
		}},
	}
}

// ---- namespaces ----

func (m *model) namespacesScreen() *screen {
	return &screen{
		title:   "Namespaces",
		columns: []col{{title: "NAMESPACE", width: 24, flex: true}, {title: "KIND", width: 6}, {title: "ID", width: 10}, {title: "ENABLED", width: 16}},
		empty:   "No enabled namespaces. Personal namespaces are enabled at login; press n to enable an org.",
		load: func(ctx context.Context) ([]row, error) {
			var ns []struct {
				Namespace string    `json:"namespace"`
				Kind      string    `json:"kind"`
				ID        string    `json:"id"`
				EnabledAt time.Time `json:"enabled_at"`
			}
			if err := m.do(ctx, http.MethodGet, "/api/v1/namespaces", nil, &ns); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(ns))
			for _, n := range ns {
				rows = append(rows, row{key: n.Namespace, cells: []string{n.Namespace, n.Kind, n.ID, date(n.EnabledAt)}})
			}
			return rows, nil
		},
		actions: []action{
			{
				key: "n", help: "enable",
				input: func(row) (string, string) {
					return "Org/group to enable, as <forge host>/<path> (you must own or administer it):", ""
				},
				run: func(ctx context.Context, _ row, ns string) (result, error) {
					if ns == "" {
						return result{status: "Nothing enabled."}, nil
					}
					var out struct {
						Namespace string `json:"namespace"`
						Kind      string `json:"kind"`
					}
					if err := m.do(ctx, http.MethodPost, "/api/v1/namespaces", map[string]string{"namespace": ns}, &out); err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Enabled %s (%s). Its repositories can now deploy.", out.Namespace, out.Kind)}, nil
				},
			},
			{
				key: "d", help: "disable", needRow: true,
				confirm: func(r row, _ string) string {
					return fmt.Sprintf("Disable %s?\nNew deploys are blocked; existing sites keep serving.", r.key)
				},
				run: func(ctx context.Context, r row, _ string) (result, error) {
					if err := m.do(ctx, http.MethodDelete, "/api/v1/namespaces/"+escapeSegments(r.key), nil, nil); err != nil {
						return result{}, err
					}
					return result{status: "Disabled " + r.key + "."}, nil
				},
			},
		},
	}
}

func escapeSegments(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// ---- invites & users (admins) ----

func (m *model) invitesScreen() *screen {
	create := func(admin bool) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, _ row, _ string) (result, error) {
			var out struct {
				ID        int64     `json:"id"`
				Code      string    `json:"code"`
				Role      string    `json:"role"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := m.do(ctx, http.MethodPost, "/api/v1/invites", map[string]any{"expires": "7d", "admin": admin}, &out); err != nil {
				return result{}, err
			}
			return result{
				status:      fmt.Sprintf("Created invite %d.", out.ID),
				revealTitle: fmt.Sprintf("Invite %d (%s, expires %s)", out.ID, out.Role, date(out.ExpiresAt)),
				reveal:      "Send this to the new person:\n\n  git pages login --server " + m.opts.Server + " --invite " + out.Code,
			}, nil
		}
	}
	return &screen{
		title:   "Invites",
		columns: []col{{title: "ID", width: 5}, {title: "ROLE", width: 7}, {title: "STATUS", width: 9}, {title: "EXPIRES", width: 16}, {title: "REDEEMED BY", width: 11, flex: true}},
		empty:   "No invites. Press n to invite someone.",
		load: func(ctx context.Context) ([]row, error) {
			var is []struct {
				ID         int64     `json:"id"`
				Role       string    `json:"role"`
				Status     string    `json:"status"`
				ExpiresAt  time.Time `json:"expires_at"`
				RedeemedBy *int64    `json:"redeemed_by"`
			}
			if err := m.do(ctx, http.MethodGet, "/api/v1/invites", nil, &is); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(is))
			for _, i := range is {
				by := "-"
				if i.RedeemedBy != nil {
					by = strconv.FormatInt(*i.RedeemedBy, 10)
				}
				rows = append(rows, row{key: strconv.FormatInt(i.ID, 10), cells: []string{
					strconv.FormatInt(i.ID, 10), i.Role, i.Status, date(i.ExpiresAt), by,
				}})
			}
			return rows, nil
		},
		actions: []action{
			{key: "n", help: "invite member", run: create(false)},
			{
				key: "A", help: "invite admin", run: create(true),
				confirm: func(row, string) string { return "Create an invite that makes the new account a server admin?" },
			},
			{
				key: "d", help: "revoke", needRow: true,
				confirm: func(r row, _ string) string { return fmt.Sprintf("Revoke invite %s?", r.key) },
				run: func(ctx context.Context, r row, _ string) (result, error) {
					if err := m.do(ctx, http.MethodDelete, "/api/v1/invites/"+r.key, nil, nil); err != nil {
						return result{}, err
					}
					return result{status: "Revoked invite " + r.key + "."}, nil
				},
			},
		},
	}
}

func (m *model) usersScreen() *screen {
	setRole := func(role string) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, r row, _ string) (result, error) {
			if err := m.do(ctx, http.MethodPatch, "/api/v1/users/"+r.key, map[string]string{"role": role}, nil); err != nil {
				return result{}, err
			}
			return result{status: fmt.Sprintf("%s is now %s.", r.cells[1], role)}, nil
		}
	}
	return &screen{
		title:   "Users",
		columns: []col{{title: "ID", width: 5}, {title: "NAME", width: 16}, {title: "ROLE", width: 7}, {title: "IDENTITIES", width: 20, flex: true}},
		load: func(ctx context.Context) ([]row, error) {
			var us []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Role       string `json:"role"`
				Identities []struct {
					Forge    string `json:"forge"`
					Username string `json:"username"`
				} `json:"identities"`
			}
			if err := m.do(ctx, http.MethodGet, "/api/v1/users", nil, &us); err != nil {
				return nil, err
			}
			rows := make([]row, 0, len(us))
			for _, u := range us {
				var ids []string
				for _, i := range u.Identities {
					ids = append(ids, i.Forge+"/"+i.Username)
				}
				rows = append(rows, row{key: strconv.FormatInt(u.ID, 10), cells: []string{
					strconv.FormatInt(u.ID, 10), u.Name, u.Role, strings.Join(ids, ", "),
				}})
			}
			return rows, nil
		},
		actions: []action{
			{
				key: "p", help: "promote to admin", needRow: true, run: setRole("admin"),
				confirm: func(r row, _ string) string { return fmt.Sprintf("Make %s a server admin?", r.cells[1]) },
			},
			{
				key: "m", help: "demote to member", needRow: true, run: setRole("member"),
				confirm: func(r row, _ string) string { return fmt.Sprintf("Make %s a regular member?", r.cells[1]) },
			},
			{
				key: "D", help: "remove account", needRow: true,
				confirm: func(r row, _ string) string {
					return fmt.Sprintf("Remove %s?\nTheir sessions and the deploy tokens they created are revoked.", r.cells[1])
				},
				run: func(ctx context.Context, r row, _ string) (result, error) {
					if err := m.do(ctx, http.MethodDelete, "/api/v1/users/"+r.key, nil, nil); err != nil {
						return result{}, err
					}
					return result{status: "Removed " + r.cells[1] + "."}, nil
				},
			},
		},
	}
}
