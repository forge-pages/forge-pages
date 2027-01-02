package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/cli/internal/login"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func (m *model) api() *api.Client { return m.opts.Client }

func (m *model) isAdmin() bool { return m.me.Account.Role == apitypes.RoleAdmin }

func (m *model) rootGroup() *group {
	screens := []*screen{m.projectsScreen(), m.namespacesScreen()}
	if m.isAdmin() {
		screens = append(screens, m.invitesScreen(), m.usersScreen())
		if m.info.ManagedTLS {
			screens = append(screens, m.tlsScreen())
		}
	}
	screens = append(screens, m.accountScreen(), m.sessionsScreen(), m.repositoriesScreen())
	return newGroup("forge-pages", screens...)
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

// deploymentSummary identifies a deployment for a comparison.
func deploymentSummary(d apitypes.Deployment) string {
	return fmt.Sprintf("%d, commit %s, %s files, created %s", d.ID, cmp.Or(format.ShortSHA(d.CommitSHA), "-"), id(d.Files), format.Date(d.CreatedAt))
}

// typedPrompt asks to type a name to confirm a deletion that can't be undone (spec 12.4).
func typedPrompt(question, name string) string {
	return question + "\n\nType " + name + " to confirm:"
}

// matchName checks the name typed into a typedPrompt.
func matchName(typed, name string) error {
	if strings.TrimSpace(typed) != name {
		return errors.New("the name doesn't match: nothing was deleted")
	}
	return nil
}

// fieldRows shows key/value pairs as rows that all carry data.
func fieldRows(kv [][2]string, links []link, data any) []row {
	rows := make([]row, len(kv))
	for i, f := range kv {
		rows[i] = row{key: f[0], links: links, cells: []string{f[0], f[1]}, data: data}
	}
	return rows
}

// ---- projects ----

func (m *model) projectsScreen() *screen {
	return &screen{
		title: "Projects", actions: []action{m.registerAction()},
		columns: []col{
			{title: "NAME", width: 18, flex: true},
			{title: "REPOSITORY", width: 24, flex: true},
			{title: "BRANCH", width: 10, drop: 1},
			{title: "PREVIEWS", width: 8, drop: 2},
			{title: "ROLE", width: 5, drop: 3},
			{title: "ACCESS PROD/PR", width: 14},
			{title: "URL", width: 24, flex: true, drop: 4},
		},
		empty: "No projects you can read. Press n to register or browse Repositories.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ps, err := m.api().Projects(ctx, opts)
			rows := make([]row, 0, len(ps.Items))
			for _, p := range ps.Items {
				repo := p.RepoRef()
				if !p.NamespaceEnabled && p.Namespace != "" {
					repo = "⚠ " + repo + " (namespace not enabled)" // flagged up front: it survives truncation
				}
				rows = append(rows, row{key: p.Name, links: projectLinks(p), data: p, cells: []string{
					p.Name, repo, p.ProductionBranch, strconv.Itoa(p.Previews), p.Permission,
					effective(p.ProductionAccess) + "/" + effective(p.PreviewAccess), p.URL,
				}})
			}
			return pageOf(ps, rows), err
		},
		enter: func(r row) *group {
			p, _ := payload[apitypes.Project](r)
			return m.projectGroup(p)
		},
	}
}

// projectLinks are the pages of a project. The site is the main one.
func projectLinks(p apitypes.Project) []link {
	return newLinks(link{"Site", p.URL}, link{"Repository", p.Links.Repository}, link{"Namespace", p.Links.Namespace},
		link{"Production branch", p.Links.ProductionBranch})
}

// projectGroup opens a project from its row in the list, which has all of the overview except the warnings
// about a private repository.
func (m *model) projectGroup(p apitypes.Project) *group {
	name := p.Name
	overview := m.overviewScreen(name)
	overview.seed = overviewRows(p)
	tokens := m.tokensScreen(name)
	tokens.refused = !p.Capabilities.ManageTokens
	return newGroup(name, overview, m.deploymentsScreen(name), m.previewsScreen(name), tokens, m.domainScreen(name))
}

// overviewRows are the fields of a project.
func overviewRows(p apitypes.Project) []row {
	kv := [][2]string{
		{"Name", p.Name},
		{"Repository", p.RepoRef()},
		{"Namespace", format.NamespaceState(p)},
		{"URL", p.URL},
		{"Production branch", p.ProductionBranch},
		{"Active deployment", format.ActiveDeployment(p)},
		{"Previews", strconv.Itoa(p.Previews)},
	}
	domainStart := len(kv)
	label := "Custom domains"
	for _, domain := range format.DomainStates(p.Domains) {
		kv = append(kv, [2]string{label, domain})
		label = ""
	}
	kv = append(kv,
		[2]string{"Production access", format.AccessLong(p.ProductionAccess)},
		[2]string{"Preview access", format.AccessLong(p.PreviewAccess)},
	)
	for _, w := range format.AccessWarnings(p.ProductionAccess, p.PreviewAccess) {
		kv = append(kv, [2]string{"⚠ Warning", w})
	}
	kv = append(kv, [2]string{"Your permission", p.Permission}, [2]string{"Created", format.Date(p.CreatedAt)})
	if p.ProductionTLS != nil {
		kv = append(kv, [2]string{"Production TLS", format.TLSSummary(*p.ProductionTLS)})
	}
	if p.PreviewTLS != nil {
		kv = append(kv, [2]string{"Preview TLS", format.PreviewTLS(*p.PreviewTLS)})
	}
	rows := fieldRows(kv, projectLinks(p), p)
	for i := range rows {
		rows[i].links = leadWith(rows[i].links, rows[i].key) // the fields are named like their links
	}
	for i, domain := range p.Domains {
		rows[domainStart+i].key = domain.Domain
	}
	return rows
}

func (m *model) overviewScreen(name string) *screen {
	change := func(target func(context.Context, string) (accessTarget, error)) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, _ row, _ string) (result, error) {
			t, err := target(ctx, name)
			if err != nil {
				return result{}, err
			}
			return changeAccess(t)
		}
	}
	return &screen{
		title:   "Overview",
		columns: []col{{title: "FIELD", width: 18}, {title: "VALUE", width: 30, flex: true}},
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			p, err := m.api().Project(ctx, name)
			if err != nil {
				return rowPage{}, err
			}
			return rowPage{rows: overviewRows(p)}, nil
		},
		actions: []action{
			{
				key: "b", help: "production branch",
				input: func(r row) (string, string) {
					p, _ := payload[apitypes.Project](r) // the project as last loaded
					return "Production branch for " + name + " (repository admins only):", p.ProductionBranch
				},
				run: func(ctx context.Context, r row, input string) (result, error) {
					if p, _ := payload[apitypes.Project](r); input == "" || input == p.ProductionBranch {
						return result{status: "Unchanged."}, nil
					}
					p, err := m.api().PatchProject(ctx, name, apitypes.ProjectPatch{ProductionBranch: &input})
					if err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Production branch of %s is now %q.", p.Name, p.ProductionBranch)}, nil
				},
			},
			{
				key: "a", help: "production access",
				run: change(m.productionTarget),
			},
			{
				key: "v", help: "preview access",
				run: change(m.previewsTarget),
			},
			{
				key: "D", help: "delete project",
				input: func(row) (string, string) {
					return typedPrompt(fmt.Sprintf("Delete project %s with all its deployments, previews and project tokens?\nThe site stops serving immediately.", name), name), ""
				},
				run: func(ctx context.Context, _ row, typed string) (result, error) {
					if err := matchName(typed, name); err != nil {
						return result{}, err
					}
					if err := m.api().DeleteProject(ctx, name); err != nil {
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
			{title: "STATUS", width: 10},
			{title: "COMMIT", width: format.SHALength},
			{title: "REF", width: 10, flex: true, drop: 2},
			{title: "ACTOR", width: 10, flex: true, drop: 3},
			{title: "FILES", width: 6, drop: 1},
			{title: "SIZE", width: 9},
			{title: "CREATED", width: 16, flex: true},
		},
		empty: "No deployments retained.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ds, err := m.api().Deployments(ctx, name, opts)
			rows := make([]row, 0, len(ds.Items))
			for _, d := range ds.Items {
				rows = append(rows, row{key: id(d.ID), links: deploymentLinks(d), data: d, cells: []string{
					id(d.ID), d.Environment, d.Status, format.ShortSHA(d.CommitSHA), cmp.Or(format.Ref(d.Ref), "-"), cmp.Or(format.TriggeredBy(d), "-"),
					id(d.Files), format.Bytes(d.Bytes), format.Date(d.CreatedAt),
				}})
			}
			return pageOf(ds, rows), err
		},
		enter: func(r row) *group {
			d, _ := payload[apitypes.Deployment](r)
			detail := m.deploymentScreen(name, d.ID)
			detail.seed = deploymentRows(d) // the list has all of it except the address of its site
			files := m.filesScreen(name, d.ID, "")
			files.refused = !d.Capabilities.ViewFiles
			return newGroup("Deployment "+r.key, detail, files)
		},
		actions: []action{m.rollbackAction(name)},
	}
}

// deploymentRows are the fields of a deployment.
func deploymentRows(d apitypes.Deployment) []row {
	var rows []row
	for _, f := range format.DeploymentFields(d) {
		rows = append(rows, fieldRows([][2]string{{f.Name, f.Value}}, newLinks(link{f.Name, f.URL}), d)...)
	}
	return rows
}

// deploymentScreen shows everything about one deployment. Each row leads to its own page only.
func (m *model) deploymentScreen(name string, deployment int64) *screen {
	return &screen{
		title:   "Deployment",
		columns: detailColumns(),
		details: true,
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			d, err := m.api().Deployment(ctx, name, deployment)
			if err != nil {
				return rowPage{}, err
			}
			return rowPage{rows: deploymentRows(d)}, nil
		},
		actions: []action{m.rollbackAction(name)},
	}
}

// deploymentLinks are the pages of a deployment. The CI run is the main one, or else the commit.
func deploymentLinks(d apitypes.Deployment) []link {
	var ls []link
	for _, f := range format.DeploymentFields(d) {
		ls = append(ls, link{f.Name, f.URL})
	}
	return leadWith(leadWith(newLinks(ls...), "Commit"), "CI run")
}

// rollbackAction makes the deployment in the row's data the active one in production.
func (m *model) rollbackAction(name string) action {
	return action{
		key: "R", help: "roll back to it", needRow: true,
		// Compares the active and the selected deployment before asking (spec 12.3).
		run: func(ctx context.Context, r row, _ string) (result, error) {
			d, _ := payload[apitypes.Deployment](r)
			if d.Environment != apitypes.EnvironmentProduction {
				return result{}, errors.New("only production deployments can be rolled back to")
			}
			p, err := m.api().Project(ctx, name)
			if err != nil {
				return result{}, err
			}
			if p.ActiveDeployment != nil && *p.ActiveDeployment == d.ID {
				return result{}, fmt.Errorf("production already serves deployment %d", d.ID)
			}
			current := "Production serves nothing now."
			if p.ActiveDeployment != nil {
				active, err := m.api().Deployment(ctx, name, *p.ActiveDeployment)
				if err != nil {
					return result{}, err
				}
				current = "Active:    " + deploymentSummary(active)
			}
			question := fmt.Sprintf("Serve deployment %d as production of %s?\n\n%s\nSelected:  %s", d.ID, name, current, deploymentSummary(d))
			return result{prompt: &action{
				confirm: func(row, string) string { return question },
				run: func(ctx context.Context, _ row, _ string) (result, error) {
					if _, err := m.api().Rollback(ctx, name, d.ID); err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Production of %s now serves deployment %d.", name, d.ID)}, nil
				},
			}}, nil
		},
	}
}

func (m *model) previewsScreen(name string) *screen {
	changePreview := func(ctx context.Context, n int64) (result, error) {
		t, err := m.previewTarget(ctx, name, n)
		if err != nil {
			return result{}, err
		}
		return changeAccess(t)
	}
	const byNumber = "Pull/merge request number (it doesn't need to be deployed yet):"
	var changeNumber func(ctx context.Context, input string) (result, error)
	changeNumber = func(ctx context.Context, input string) (result, error) {
		n, err := parsePreview(input)
		if err != nil {
			return promptStep(withProblem(errText(err), byNumber), input, changeNumber)
		}
		return changePreview(ctx, n)
	}
	return &screen{
		title: "Previews",
		columns: []col{
			{title: "PREVIEW", width: 8},
			{title: "ACCESS", width: 18},
			{title: "URL", width: 30, flex: true},
			{title: "UPDATED", width: 16, drop: 1},
			{title: "EXPIRES", width: 16},
		},
		empty: "No previews. Pull/merge requests get one when their pipeline deploys; A sets one's access before that.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ps, err := m.api().Previews(ctx, name, opts)
			rows := make([]row, 0, len(ps.Items))
			for _, p := range ps.Items {
				rows = append(rows, row{key: format.PreviewName(p.Number), links: newLinks(link{"Preview site", p.URL}, link{"Pull request", p.PullRequestURL}), data: p, cells: []string{
					format.PreviewName(p.Number), format.Access(p.Access), p.URL, format.Date(p.UpdatedAt), format.Date(p.ExpiresAt),
				}})
			}
			return pageOf(ps, rows), err
		},
		actions: []action{
			{
				key: "a", help: "access", needRow: true,
				run: func(ctx context.Context, r row, _ string) (result, error) {
					p, _ := payload[apitypes.Preview](r)
					return changePreview(ctx, p.Number)
				},
			},
			{
				key: "A", help: "access by PR number",
				input: func(row) (string, string) { return byNumber, "" },
				run:   func(ctx context.Context, _ row, input string) (result, error) { return changeNumber(ctx, input) },
			},
			{
				key: "d", help: "delete preview", needRow: true,
				confirm: func(r row, _ string) string { return fmt.Sprintf("Delete preview %s of %s?", r.key, name) },
				run: func(ctx context.Context, r row, _ string) (result, error) {
					p, _ := payload[apitypes.Preview](r)
					if _, err := m.api().DeletePreview(ctx, name, p.Number); err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Deleted preview %s.", r.key)}, nil
				},
			},
		},
	}
}

// effective is an environment's effective mode for narrow columns.
func effective(a *apitypes.EnvironmentAccess) string {
	if a == nil {
		return "-"
	}
	return a.Effective
}

func (m *model) tokensScreen(name string) *screen {
	create := func(ctx context.Context, req apitypes.TokenCreateRequest) (result, error) {
		t, err := m.api().CreateToken(ctx, name, req)
		if err != nil {
			return result{}, err
		}
		return result{
			status:      fmt.Sprintf("Created project token %d.", t.ID),
			revealTitle: fmt.Sprintf("Project token %d for %s (%s; expires %s)", t.ID, t.Repo, format.TokenScopesLong(t), format.DateP(t.ExpiresAt)),
			reveal:      t.Token + "\n\nUse it as FORGE_PAGES_TOKEN. Send it only to the site's final hostname.",
		}, nil
	}
	return &screen{
		title: "Tokens",
		columns: []col{
			{title: "ID", width: 5},
			{title: "SCOPES", width: 24},
			{title: "DESCRIPTION", width: 14, flex: true},
			{title: "CREATED", width: 16, drop: 2},
			{title: "EXPIRES", width: 16},
			{title: "LAST USED", width: 16, drop: 1},
		},
		empty: "No project tokens. CI with identity tokens needs none to deploy; jobs reading protected sites do.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ts, err := m.api().Tokens(ctx, name, opts)
			rows := make([]row, 0, len(ts.Items))
			for _, t := range ts.Items {
				rows = append(rows, row{key: id(t.ID), links: newLinks(link{"Pull request", t.PullRequestURL}), data: t, cells: []string{
					id(t.ID), format.TokenScopes(t), t.Description, format.Date(t.CreatedAt), format.DateP(t.ExpiresAt), format.DateP(t.LastUsedAt),
				}})
			}
			return pageOf(ts, rows), err
		},
		actions: []action{
			tokenFlow(create),
			{
				key: "d", help: "revoke", needRow: true,
				confirm: func(r row, _ string) string { return fmt.Sprintf("Revoke project token %s?", r.key) },
				run: func(ctx context.Context, r row, _ string) (result, error) {
					t, _ := payload[apitypes.ProjectToken](r)
					if err := m.api().RevokeToken(ctx, t.ID); err != nil {
						return result{}, err
					}
					return result{status: "Revoked project token " + r.key + "."}, nil
				},
			},
		},
	}
}

// domainRows shows each custom domain's state from the last DNS check, its TLS status and, for a
// failing one, the DNS records that check found missing or wrong. Every row is keyed by its domain, so
// actions apply to the domain it belongs to.
func domainRows(st apitypes.DomainStatus) []row {
	var rows []row
	for _, d := range st.Domains {
		add := func(field, value string) {
			rows = append(rows, row{key: d.Domain, cells: []string{field, value}, links: siteLink(d.Domain), data: d})
		}
		add(d.Domain, format.DomainStatus(d)+" · "+format.DomainChecked(d))
		if d.NeedsTXT {
			add("  TXT", d.TXTRecord+" = "+strconv.Quote(d.TXTValue))
		}
		if d.NeedsRouting {
			add("  CNAME", d.Domain+" → "+d.CNAMETarget)
			v4, v6 := apitypes.SplitAddresses(st.ServerAddresses)
			if len(v4)+len(v6) == 0 {
				add("  or A/AAAA", d.Domain+" → this server")
			}
			label := "  or A"
			for _, ip := range v4 {
				add(label, d.Domain+" → "+ip)
				label = "  and A"
			}
			label = "  and AAAA"
			if len(v4) == 0 {
				label = "  or AAAA"
			}
			for _, ip := range v6 {
				add(label, d.Domain+" → "+ip)
			}
		}
		if d.LastError != "" {
			add("  Last error", d.LastError)
		}
		if s := format.DomainTLS(d); s != "" {
			add("  TLS", s)
		}
	}
	return rows
}

func (m *model) domainScreen(name string) *screen {
	return &screen{
		title:   "Domains",
		columns: []col{{title: "DOMAIN", width: 24}, {title: "DNS STATUS / RECORDS NEEDED / TLS", width: 30, flex: true}},
		empty:   "No custom domain. Set `domains:` in forge-pages.yml and deploy production.",
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			st, err := m.api().Domain(ctx, name)
			return rowPage{rows: domainRows(st)}, err
		},
		enter:   func(r row) *group { return newGroup(r.key, m.domainDetailsScreen(name, r.key)) },
		actions: m.domainActions(name),
	}
}

// domainActions check a domain's DNS and, for admins, retry its certificate. They apply to the
// domain in the row's data.
func (m *model) domainActions(name string) []action {
	as := []action{{
		key: "c", help: "check DNS now", needRow: true,
		run: func(ctx context.Context, r row, _ string) (result, error) {
			d, _ := payload[apitypes.Domain](r)
			st, err := m.api().RecheckDomain(ctx, name, d.Domain)
			if err != nil {
				return result{}, err
			}
			if len(st.Domains) != 1 {
				return result{}, fmt.Errorf("expected a DNS check for %s", d.Domain)
			}
			return result{status: d.Domain + " " + format.DomainVerification(st.Domains[0]) + "."}, nil
		},
	}}
	if m.isAdmin() {
		as = append(as, m.retryTLS(func(r row) (string, error) {
			d, _ := payload[apitypes.Domain](r)
			switch {
			case d.TLS == nil:
				return "", errors.New("this server manages no certificates")
			case !d.Verified:
				return "", fmt.Errorf("%s gets a certificate once its DNS is verified", d.Domain)
			}
			return d.Domain, nil
		}))
	}
	return as
}

// domainDetailsScreen shows everything about one custom domain, with long texts in full.
func (m *model) domainDetailsScreen(name, domain string) *screen {
	return &screen{
		title:   "Domain",
		columns: detailColumns(),
		details: true,
		empty:   domain + " is no longer a custom domain of " + name + ".",
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			st, err := m.api().Domain(ctx, name)
			if err != nil {
				return rowPage{}, err
			}
			for _, d := range st.Domains {
				if d.Domain != domain {
					continue
				}
				kv := [][2]string{{"DNS", format.DomainStatus(d)}, {"DNS checked", format.DateP(d.CheckedAt)}}
				if d.FailingSince != nil {
					kv = append(kv, [2]string{"DNS failing since", format.Date(*d.FailingSince)})
				}
				if d.LastError != "" {
					kv = append(kv, [2]string{"DNS error", d.LastError})
				}
				for _, step := range format.DomainSteps(d, st.ServerAddresses) {
					kv = append(kv, [2]string{"To do", step})
				}
				switch {
				case d.TLS == nil:
				case !d.Verified:
					kv = append(kv, [2]string{"TLS", format.DomainTLS(d)})
				default:
					kv = append(kv, tlsFields(*d.TLS)...)
				}
				return rowPage{rows: fieldRows(kv, siteLink(d.Domain), d)}, nil
			}
			return rowPage{}, nil
		},
		actions: m.domainActions(name),
	}
}

// ---- certificates ----

func detailColumns() []col {
	return []col{{title: "FIELD", width: 18}, {title: "VALUE", width: 30, flex: true}}
}

// wrapDetails continues long values on rows of their own, which belong to the same field. They are as
// wide as their column on a terminal of this width, up to 56 cells.
func wrapDetails(rows []row, width int) []row {
	const padding = 2
	width = min(max(width-detailColumns()[0].width-2*padding, 10), 56)
	style := lipgloss.NewStyle().Width(width)
	var out []row
	for _, r := range rows {
		field := r.cells[0]
		for _, text := range strings.Split(r.cells[1], "\n") {
			for _, l := range strings.Split(style.Render(format.Printable(text)), "\n") {
				part := r
				part.cells = []string{field, strings.TrimRight(l, " ")}
				out = append(out, part)
				field = ""
			}
		}
	}
	return out
}

// tlsFields are a certificate's details.
func tlsFields(s apitypes.TLSStatus) [][2]string {
	kv := [][2]string{{"TLS", format.TLSState(s)}, {"Expires", format.DateP(s.ExpiresAt)}}
	if s.NextAttempt != nil {
		kv = append(kv, [2]string{"Next attempt", format.Date(*s.NextAttempt)})
	}
	if s.LastError != "" {
		kv = append(kv, [2]string{"TLS error", s.LastError})
	}
	if s.RenewalError != "" {
		kv = append(kv, [2]string{"Renewal failing", s.RenewalError})
	}
	return kv
}

// retryTLS provisions a row's certificate now (admins); hostname names it.
func (m *model) retryTLS(hostname func(r row) (string, error)) action {
	return action{
		key: "r", help: "retry TLS", needRow: true,
		run: func(ctx context.Context, r row, _ string) (result, error) {
			h, err := hostname(r)
			if err != nil {
				return result{}, err
			}
			s, err := m.api().RetryTLS(ctx, h)
			if err != nil {
				return result{}, err
			}
			return result{status: format.TLSRetryMessage(s)}, nil
		},
	}
}

// retryCertificate is retryTLS for rows that carry a certificate.
func (m *model) retryCertificate() action {
	return m.retryTLS(func(r row) (string, error) {
		s, _ := payload[apitypes.TLSStatus](r)
		return s.Hostname, nil
	})
}

// tlsScreen lists every certificate the server manages (admins).
func (m *model) tlsScreen() *screen {
	return &screen{
		title: "TLS",
		columns: []col{
			{title: "HOSTNAME", width: 24, flex: true},
			{title: "STATE", width: 13},
			{title: "EXPIRES", width: 16, drop: 1},
			{title: "NEXT ATTEMPT", width: 16, drop: 2},
			{title: "PROBLEM", width: 10, flex: true},
		},
		empty: "This server manages no certificates.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			certs, err := m.api().TLS(ctx, opts)
			rows := make([]row, 0, len(certs.Items))
			for _, s := range certs.Items { // the server puts those needing attention first
				rows = append(rows, row{key: s.Hostname, links: certificateLink(s), data: s, cells: []string{
					s.Hostname, format.TLSState(s), format.DateP(s.ExpiresAt), format.DateP(s.NextAttempt), format.TLSProblem(s),
				}})
			}
			return pageOf(certs, rows), err
		},
		enter:   func(r row) *group { return newGroup(r.key, m.certificateScreen(r.key)) },
		actions: []action{m.retryCertificate()},
	}
}

// siteLink is the site at one of this server's hostnames.
func siteLink(hostname string) []link { return newLinks(link{"Site", "https://" + hostname}) }

// certificateLink is the site a certificate serves; a wildcard names none.
func certificateLink(s apitypes.TLSStatus) []link {
	if strings.HasPrefix(s.Hostname, "*.") {
		return nil
	}
	return siteLink(s.Hostname)
}

func (m *model) certificateScreen(hostname string) *screen {
	return &screen{
		title:   "Certificate",
		columns: detailColumns(),
		details: true,
		empty:   "The server no longer needs a certificate for " + hostname + ".",
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			certs, err := m.api().TLS(ctx, api.ListOptions{Hostname: hostname})
			if err != nil || len(certs.Items) == 0 {
				return rowPage{}, err
			}
			s := certs.Items[0]
			kv := [][2]string{{"Hostname", s.Hostname}}
			if s.Project != "" {
				kv = append(kv, [2]string{"Project", s.Project})
			}
			return rowPage{rows: fieldRows(append(kv, tlsFields(s)...), certificateLink(s), s)}, nil
		},
		actions: []action{m.retryCertificate()},
	}
}

// ---- namespaces ----

// impactPage is how much of an impact a question about it names.
var impactPage = api.ListOptions{Size: 100}

// andMore counts the rows of an impact that impactPage left out.
func andMore(l api.List[wire.Impact]) string {
	if n := l.Total - len(l.Items); n > 0 {
		return fmt.Sprintf(" and %d more", n)
	}
	return ""
}

func (m *model) namespacesScreen() *screen {
	disable := func(deleteProjects bool) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, r row, _ string) (result, error) {
			res, err := m.api().DisableNamespace(ctx, r.key, deleteProjects)
			if err != nil {
				return result{}, err
			}
			if deleteProjects {
				return result{status: fmt.Sprintf("Disabled %s and deleted its projects (%d).", r.key, res.DeletedProjects)}, nil
			}
			return result{status: "Disabled " + r.key + ". Its sites keep serving."}, nil
		}
	}
	return &screen{
		title: "Namespaces",
		columns: []col{
			{title: "NAMESPACE", width: 22, flex: true},
			{title: "KIND", width: 5, drop: 2},
			{title: "MEMBERS", width: 12},
			{title: "ENABLED BY", width: 12, flex: true, drop: 1},
			{title: "ENABLED", width: 16, drop: 3},
		},
		empty:  "No enabled namespaces. Personal namespaces are enabled at login; press n to enable an org.",
		forges: true,
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			ns, err := m.api().Namespaces(ctx, opts)
			rows := make([]row, 0, len(ns.Items))
			for _, n := range ns.Items {
				rows = append(rows, row{key: n.Namespace, links: newLinks(link{"Namespace", n.ForgeURL}), data: n, cells: []string{
					n.Namespace, n.Kind, format.Members(n), format.AccountLabel(n.EnabledBy, n.EnabledByName), format.Date(n.EnabledAt),
				}})
			}
			return pageOf(ns, rows), err
		},
		enter: func(r row) *group { return newGroup(r.key, m.membersScreen(r.key)) },
		actions: []action{
			{
				key: "n", help: "enable or join",
				input: func(row) (string, string) {
					initial := ""
					if len(m.forges) == 1 {
						initial = m.forges[0] + "/"
					}
					return "Org/group to enable or join, as <forge host>/<path> (you must own or administer it):", initial
				},
				run: func(ctx context.Context, _ row, ns string) (result, error) {
					if ns == "" || strings.HasSuffix(ns, "/") {
						return result{status: "Nothing enabled."}, nil
					}
					return m.enableNamespace(ctx, ns)
				},
			},
			{
				key: "x", help: "leave", needRow: true,
				confirm: func(r row, _ string) string {
					return fmt.Sprintf("Leave %s?\nIf you're its last member, it keeps deploying but is shown without members.", r.key)
				},
				run: func(ctx context.Context, r row, _ string) (result, error) {
					res, err := m.api().LeaveNamespace(ctx, r.key)
					if err != nil {
						return result{}, err
					}
					return result{status: format.MembershipMessage("Left "+r.key+".", res)}, nil
				},
			},
			{
				key: "d", help: "disable", needRow: true, run: disable(false),
				confirm: func(r row, _ string) string {
					return fmt.Sprintf("Disable %s?\nNew deploys are blocked; existing sites keep serving.", r.key)
				},
			},
			{
				key: "D", help: "disable + delete projects", needRow: true,
				run: func(ctx context.Context, r row, _ string) (result, error) {
					impact, err := m.api().NamespaceImpact(ctx, r.key, impactPage)
					if err != nil {
						return result{}, err
					}
					var names []string
					for _, i := range impact.Items {
						names = append(names, i.Name)
					}
					affected := "It has no projects."
					if len(names) > 0 {
						affected = fmt.Sprintf("Projects: %s%s.", strings.Join(names, ", "), andMore(impact))
					}
					question := fmt.Sprintf("Disable %s and DELETE all its projects?\n%s\nTheir sites, previews and deployments are removed. This can't be undone.", r.key, affected)
					return result{prompt: &action{
						input: func(row) (string, string) { return typedPrompt(question, r.key), "" },
						run: func(ctx context.Context, _ row, typed string) (result, error) {
							if err := matchName(typed, r.key); err != nil {
								return result{}, err
							}
							return disable(true)(ctx, r, "")
						},
					}}, nil
				},
			},
		},
	}
}

// everyIdentity is the choice that joins a namespace with each identity that owns it.
const everyIdentity = "all"

// enableNamespace enables or joins a namespace. With several identities on its forge it asks which
// one joins (spec 12.5).
func (m *model) enableNamespace(ctx context.Context, ns string) (result, error) {
	me, err := m.api().Me(ctx) // identities may have been linked since the start
	if err != nil {
		return result{}, err
	}
	host, _, _ := strings.Cut(ns, "/")
	identities := []option{{value: everyIdentity, hint: "Every identity that owns it"}}
	for _, i := range me.Identities {
		if i.Forge == host {
			identities = append(identities, option{value: i.Ref()})
		}
	}
	enable := func(ctx context.Context, _ row, identity string) (result, error) {
		if identity == everyIdentity {
			identity = ""
		}
		n, err := m.api().EnableNamespace(ctx, ns, identity)
		if err != nil {
			return result{}, err
		}
		return result{status: format.EnableMessage(n)}, nil
	}
	if len(identities) <= 2 {
		return enable(ctx, row{}, "")
	}
	return result{prompt: &action{
		choose: func(row) choices {
			return choices{prompt: "Join " + ns + " with", options: identities, initial: []string{everyIdentity}}
		},
		run: enable,
	}}, nil
}

// membersScreen lists a namespace's members; admins can remove them.
func (m *model) membersScreen(ns string) *screen {
	s := &screen{
		title: "Members",
		columns: []col{
			{title: "IDENTITY", width: 20, flex: true},
			{title: "ACCOUNT", width: 14, flex: true, drop: 1},
			{title: "STATUS", width: 18},
			{title: "JOINED", width: 16, drop: 2},
		},
		empty: "No members: nobody here vouches for " + ns + " until an owner joins it (n on the Namespaces tab).",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			members, err := m.api().Members(ctx, ns, opts)
			var rows []row
			for _, mem := range members.Items {
				status := cmp.Or(format.MemberFlag(mem), mem.Status)
				rows = append(rows, row{key: mem.Identity, links: newLinks(link{mem.Identity, mem.ForgeURL}), data: mem, cells: []string{mem.Identity, mem.AccountName, status, format.Date(mem.JoinedAt)}})
			}
			return pageOf(members, rows), err
		},
	}
	if m.isAdmin() {
		s.actions = append(s.actions, action{
			key: "D", help: "remove member", needRow: true,
			confirm: func(r row, _ string) string {
				return fmt.Sprintf("Remove %s from %s?\nA personal namespace that loses its member is disabled.", r.key, ns)
			},
			run: func(ctx context.Context, r row, _ string) (result, error) {
				res, err := m.api().RemoveMember(ctx, ns, r.key)
				if err != nil {
					return result{}, err
				}
				return result{status: format.MembershipMessage("Removed "+r.key+" from "+ns+".", res), pop: res.Disabled}, nil
			},
		})
	}
	return s
}

// ---- invites & users (admins) ----

func (m *model) invitesScreen() *screen {
	invite := func(admin bool) func(context.Context, row, string) (result, error) {
		return func(context.Context, row, string) (result, error) {
			return m.askInviteExpiry(apitypes.InviteCreateRequest{Expires: api.DefaultInviteExpiry, Admin: admin}, "")
		}
	}
	return &screen{
		title: "Invites",
		columns: []col{
			{title: "ID", width: 5},
			{title: "ROLE", width: 7},
			{title: "STATUS", width: 9},
			{title: "EXPIRES", width: 16},
			{title: "CREATED BY", width: 16, drop: 1},
			{title: "REDEEMED BY", width: 16, flex: true},
		},
		empty: "No invites. Press n to invite someone.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			is, err := m.api().Invites(ctx, opts)
			rows := make([]row, 0, len(is.Items))
			for _, i := range is.Items {
				rows = append(rows, row{key: id(i.ID), data: i, cells: []string{
					id(i.ID), i.Role, i.Status, format.Date(i.ExpiresAt),
					format.AccountLabel(i.CreatedBy, i.CreatedByName), format.AccountLabel(i.RedeemedBy, i.RedeemedByName),
				}})
			}
			return pageOf(is, rows), err
		},
		actions: []action{
			{key: "n", help: "invite member", run: invite(false)},
			{
				key: "A", help: "invite admin", run: invite(true),
				confirm: func(row, string) string { return "Create an invite that makes the new account a server admin?" },
			},
			{
				key: "d", help: "revoke", needRow: true,
				confirm: func(r row, _ string) string { return fmt.Sprintf("Revoke invite %s?", r.key) },
				run: func(ctx context.Context, r row, _ string) (result, error) {
					inv, _ := payload[apitypes.Invite](r)
					if err := m.api().RevokeInvite(ctx, inv.ID); err != nil {
						return result{}, err
					}
					return result{status: "Revoked invite " + r.key + "."}, nil
				},
			},
		},
	}
}

// askInviteExpiry asks how long an invite is valid, then creates it. problem is why it asks again.
func (m *model) askInviteExpiry(req apitypes.InviteCreateRequest, problem string) (result, error) {
	return promptStep(withProblem(problem, "Expires after (e.g. 7d or 12h):"), req.Expires, func(ctx context.Context, expires string) (result, error) {
		req.Expires = cmp.Or(expires, api.DefaultInviteExpiry)
		inv, err := m.api().CreateInvite(ctx, req)
		if e, ok := apierr.As(err); ok && e.Code == "invalid_expiry" {
			return m.askInviteExpiry(req, errText(err))
		}
		if err != nil {
			return result{}, err
		}
		reveal := "Send this to the new person:\n\n  git pages login --server " + m.api().Server() + " --invite " + inv.Code
		if inv.BrowserURL != "" {
			reveal += "\n\nOr they open this link to join in a browser:\n\n  " + inv.BrowserURL
		}
		return result{
			status:      fmt.Sprintf("Created invite %d.", inv.ID),
			revealTitle: fmt.Sprintf("Invite %d (%s, expires %s)", inv.ID, inv.Role, format.Date(inv.ExpiresAt)),
			reveal:      reveal,
		}, nil
	})
}

func (m *model) usersScreen() *screen {
	user := func(r row) apitypes.User { u, _ := payload[apitypes.User](r); return u }
	// Names can repeat, so questions about an account carry its id.
	account := func(r row) string { return fmt.Sprintf("%s (account %d)", user(r).Name, user(r).ID) }
	setRole := func(role string) func(context.Context, row, string) (result, error) {
		return func(ctx context.Context, r row, _ string) (result, error) {
			u := user(r)
			if _, err := m.api().PatchUser(ctx, u.ID, apitypes.UserPatch{Role: &role}); err != nil {
				return result{}, err
			}
			return result{status: fmt.Sprintf("%s is now %s.", u.Name, role)}, nil
		}
	}
	return &screen{
		title: "Users", enter: func(r row) *group { u := user(r); return newGroup(u.Name, m.impactScreen(u)) },
		columns: []col{
			{title: "ID", width: 5},
			{title: "NAME", width: 16},
			{title: "ROLE", width: 7},
			{title: "IDENTITIES", width: 20, flex: true},
			{title: "PERSONAL NAMESPACES", width: 20, flex: true, drop: 1},
		},
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			us, err := m.api().Users(ctx, opts)
			rows := make([]row, 0, len(us.Items))
			for _, u := range us.Items {
				rows = append(rows, row{key: id(u.ID), links: identityLinks(u.Identities...), data: u, cells: []string{
					id(u.ID), u.Name, u.Role, format.Identities(u.Identities), strings.Join(u.PersonalNamespaces, ", "),
				}})
			}
			return pageOf(us, rows), err
		},
		actions: []action{
			{
				key: "x", help: "revoke sessions", needRow: true, confirm: func(r row, _ string) string {
					return "Revoke all sessions of " + account(r) + "?\nThey have to log in again everywhere."
				}, run: func(ctx context.Context, r row, _ string) (result, error) {
					return result{status: "Sessions revoked."}, m.api().RevokeAll(ctx, user(r).ID)
				},
			},
			{
				key: "p", help: "promote to admin", needRow: true, run: setRole(apitypes.RoleAdmin),
				confirm: func(r row, _ string) string { return fmt.Sprintf("Make %s a server admin?", account(r)) },
			},
			{
				key: "m", help: "demote to member", needRow: true, run: setRole(apitypes.RoleMember),
				confirm: func(r row, _ string) string { return fmt.Sprintf("Make %s a regular member?", account(r)) },
			},
			{
				key: "e", help: "rename", needRow: true,
				input: func(r row) (string, string) { return "New name for " + account(r), user(r).Name },
				run: func(ctx context.Context, r row, name string) (result, error) {
					u := user(r)
					acc, err := m.api().PatchUser(ctx, u.ID, apitypes.UserPatch{Name: &name})
					if err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("%s is now named %s.", u.Name, acc.Name)}, nil
				},
			},
			{
				key: "D", help: "remove account", needRow: true,
				run: func(ctx context.Context, r row, _ string) (result, error) {
					u := user(r)
					impact, err := m.api().UserImpact(ctx, u.ID, impactPage)
					if err != nil {
						return result{}, err
					}
					question := fmt.Sprintf("Remove %s?\nAll their sessions end. %s", account(r), format.Impact(impact.Items))
					if more := andMore(impact); more != "" {
						question += "\nNot everything is listed (" + strings.TrimSpace(more) + "). Press enter on the account to see everything."
					}
					return result{prompt: &action{
						input: func(row) (string, string) { return typedPrompt(question, u.Name), "" },
						run: func(ctx context.Context, _ row, typed string) (result, error) {
							if err := matchName(typed, u.Name); err != nil {
								return result{}, err
							}
							if err := m.api().RemoveUser(ctx, u.ID); err != nil {
								return result{}, err
							}
							return result{status: "Removed " + u.Name + "."}, nil
						},
					}}, nil
				},
			},
		},
	}
}

// ---- account ----

// identityLinks are the profiles of forge identities.
func identityLinks(ids ...apitypes.Identity) []link {
	ls := make([]link, len(ids))
	for i, id := range ids {
		ls[i] = link{id.Ref(), id.ForgeURL}
	}
	return newLinks(ls...)
}

func (m *model) accountScreen() *screen {
	identity := func(r row) apitypes.Identity { i, _ := payload[apitypes.Identity](r); return i }
	return &screen{
		title:   "Account",
		columns: []col{{title: "FORGE", width: 16, flex: true}, {title: "USERNAME", width: 16, flex: true}, {title: "USER ID", width: 10, drop: 1}, {title: "TOKEN", width: 24, flex: true}},
		empty:   "No linked forge identities. Press n to link one.",
		forges:  true,
		load: func(ctx context.Context, _ api.ListOptions) (rowPage, error) {
			me, err := m.api().Me(ctx)
			rows := make([]row, 0, len(me.Identities))
			for _, i := range me.Identities {
				tok := "stored"
				if !i.LoggedIn {
					tok = "none (log in with it again)"
				}
				rows = append(rows, row{key: i.Ref(), links: identityLinks(i), data: i, cells: []string{i.Forge, i.Username, i.UserID, tok}})
			}
			return rowPage{rows: rows}, err
		},
		actions: []action{
			{
				key: "n", help: "link identity",
				choose: func(row) choices {
					switch len(m.forges) {
					case 0:
						return choices{} // the server picks its only login forge, or explains
					case 1:
						return choices{initial: m.forges}
					}
					c := choices{prompt: "Link an identity on", initial: m.forges[:1]}
					for _, host := range m.forges {
						c.options = append(c.options, option{value: host})
					}
					return c
				},
				run: m.link,
			},
			{
				key: "d", help: "unlink", needRow: true,
				confirm: func(r row, _ string) string {
					return fmt.Sprintf("Unlink %s from your account?\nYou can no longer log in with it, and it no longer counts for your permissions. It leaves its namespaces: its personal one is disabled, and others may be left without members.", r.key)
				},
				run: func(ctx context.Context, r row, _ string) (result, error) {
					if _, err := m.api().UnlinkIdentity(ctx, identity(r).ID); err != nil {
						return result{}, err
					}
					return result{status: fmt.Sprintf("Unlinked %s.", r.key)}, nil
				},
			},
		},
	}
}

// link starts linking a forge identity to the logged-in account, then waits for the login.
func (m *model) link(ctx context.Context, _ row, forgeHost string) (result, error) {
	s, err := login.Begin(ctx, m.api(), apitypes.LoginStartRequest{Forge: forgeHost}, login.Options{Link: true, Interval: m.opts.Poll})
	if err != nil {
		return result{}, err
	}
	var text string
	if s.IsDevice() {
		text = "Open " + s.Start.VerificationURI + " and enter the code:\n\n  " + sKey.Render(s.Start.UserCode)
	} else {
		text = "Log in in your browser. If it didn't open, visit:\n\n  " + s.Start.BrowserURL
	}
	text += "\n\nSign in as the forge user you want to link: to link another user of the same forge, sign out there first or use a private window."
	title := "Link a forge identity"
	if forgeHost != "" {
		title = "Link a " + forgeHost + " identity"
	}
	w := linkWait(title, text, s)
	poll := w.run
	w.run = func(ctx context.Context) (result, error) {
		if m.opts.Open != nil && s.URL() != "" {
			_ = m.opts.Open(s.URL()) // the dialog shows the URL
		}
		return poll(ctx)
	}
	return result{wait: w}, nil
}

// linkWait waits for a link login; when the browser shows a confirmation code, it asks for it
// and waits again.
func linkWait(title, text string, s *login.Session) *wait {
	return &wait{title: title, text: text, run: func(ctx context.Context) (result, error) {
		res, err := s.Wait(ctx, nil)
		switch {
		case errors.Is(err, login.ErrConfirmationRequired):
			return result{prompt: &action{
				input: func(row) (string, string) { return "Paste the confirmation code from your browser", "" },
				run: func(_ context.Context, _ row, code string) (result, error) {
					s.Confirm(code)
					return result{wait: linkWait(title, text, s)}, nil
				},
			}}, nil
		case errors.Is(err, login.ErrExpired):
			return result{}, errors.New("the login timed out; press n to try again")
		case err != nil:
			return result{}, err
		}
		return result{status: "Linked the identity to " + res.Account.Name + "."}, nil
	}}
}
