package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func projectCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "List, inspect, configure and delete projects"}
	cmd.AddCommand(listCmd(g, list[apitypes.Project]{
		projectFilters: true,
		use:            "list", short: "List projects you can read",
		fetch: func(ctx context.Context, c *api.Client, _ []string, opts api.ListOptions) (api.List[apitypes.Project], error) {
			return c.Projects(ctx, opts)
		},
		header: "NAME\tREPO\tBRANCH\tPREVIEWS\tPERMISSION\tPRODUCTION ACCESS\tPREVIEW ACCESS\tURL",
		row: func(p apitypes.Project) []string {
			row := []string{
				p.Name, p.RepoRef(), p.ProductionBranch, strconv.Itoa(p.Previews), p.Permission,
				format.Access(p.ProductionAccess), format.Access(p.PreviewAccess), p.URL,
			}
			if w := format.ProjectWarning(p); w != "" {
				row = append(row, w)
			}
			return row
		},
	}))
	cmd.AddCommand(&cobra.Command{
		Use: "show <project>", Short: "Show a project (by name or <host>/<owner>/<repo>)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(nil))
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			p, err := c.Project(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(p, func(w io.Writer) { printProject(w, p) })
			return nil
		},
	})
	cmd.AddCommand(projectCreateCmd(g), projectSetCmd(g), projectAccessCmd(g))
	var yes bool
	del := &cobra.Command{
		Use: "delete <project>", Short: "Delete a project, its deployments, previews and project tokens (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.IsAdmin))
			if err != nil {
				return err
			}
			if err := g.confirm(yes, fmt.Sprintf("Delete project %s and all its deployments?", args[0])); err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if err := c.DeleteProject(cmd.Context(), args[0]); err != nil {
				return err
			}
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Deleted %s.\n", args[0]) })
			return nil
		},
	}
	del.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(del)
	return cmd
}

func printProject(w io.Writer, p apitypes.Project) {
	fmt.Fprintf(w, "Name:               %s\n", p.Name)
	fmt.Fprintf(w, "Repository:         %s\n", p.RepoRef())
	if p.Namespace != "" {
		fmt.Fprintf(w, "Namespace:          %s\n", format.NamespaceState(p))
	}
	fmt.Fprintf(w, "URL:                %s\n", p.URL)
	fmt.Fprintf(w, "Production branch:  %s\n", p.ProductionBranch)
	fmt.Fprintf(w, "Active deployment:  %s\n", format.ActiveDeployment(p))
	fmt.Fprintf(w, "Previews:           %d\n", p.Previews)
	if len(p.Domains) > 0 {
		label := "Custom domains:"
		for _, domain := range format.DomainStates(p.Domains) {
			fmt.Fprintf(w, "%-20s%s\n", label, domain)
			label = ""
		}
	}
	if p.ProductionTLS != nil {
		fmt.Fprintf(w, "Production TLS:     %s\n", format.TLSSummary(*p.ProductionTLS))
	}
	if p.PreviewTLS != nil {
		fmt.Fprintf(w, "Preview TLS:        %s\n", format.PreviewTLS(*p.PreviewTLS))
	}
	fmt.Fprintf(w, "Production access:  %s\n", format.AccessLong(p.ProductionAccess))
	fmt.Fprintf(w, "Preview access:     %s\n", format.AccessLong(p.PreviewAccess))
	if p.RepoPrivate != nil {
		fmt.Fprintf(w, "Repository is:      %s\n", format.RepoVisibility(*p.RepoPrivate))
	}
	fmt.Fprintf(w, "Your permission:    %s\n", p.Permission)
	fmt.Fprintf(w, "Created:            %s\n", format.Date(p.CreatedAt))
	printAccessWarnings(w, p.ProductionAccess, p.PreviewAccess)
}

// ---- deployments & rollback ----

func deploymentCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "deployment", Short: "Inspect deployments", Aliases: []string{"deployments"}}
	cmd.AddCommand(listCmd(g, projectList(list[apitypes.Deployment]{
		use: "list <project>", short: "List a project's retained deployments",
		header: "ID\tENVIRONMENT\tSTATUS\tCOMMIT\tFILES\tSIZE\tCREATED",
		row: func(d apitypes.Deployment) []string {
			return []string{
				strconv.FormatInt(d.ID, 10), d.Environment, d.Status, format.ShortSHA(d.CommitSHA),
				strconv.FormatInt(d.Files, 10), format.Bytes(d.Bytes), format.Date(d.CreatedAt),
			}
		},
	}, projectArg(nil), (*api.Client).Deployments)))
	cmd.AddCommand(&cobra.Command{
		Use: "show <project> <deployment-id>", Short: "Show one deployment", Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(nil), deploymentArg())
			if err != nil {
				return err
			}
			id, err := intArg(args[1], "deployment id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			d, err := c.Deployment(cmd.Context(), args[0], id)
			if err != nil {
				return err
			}
			g.emit(d, func(w io.Writer) {
				fmt.Fprintf(w, "Deployment:   %d\n", d.ID)
				fmt.Fprintf(w, "Environment:  %s\n", d.Environment)
				fmt.Fprintf(w, "Status:       %s\n", d.Status)
				fmt.Fprintf(w, "Commit:       %s\n", cmp.Or(d.CommitSHA, "-"))
				fmt.Fprintf(w, "Ref:          %s\n", cmp.Or(d.Ref, "-"))
				fmt.Fprintf(w, "Files:        %d (%s)\n", d.Files, format.Bytes(d.Bytes))
				fmt.Fprintf(w, "Created:      %s by %s\n", format.Date(d.CreatedAt), cmp.Or(d.CreatedBy, "-"))
			})
			return nil
		},
	})
	return cmd
}

func rollbackCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use: "rollback <project> [<deployment-id>]", Short: "Reactivate an earlier production deployment (default: the previous one)",
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.CanWrite))
			if err != nil {
				return err
			}
			var id int64
			if len(args) == 2 {
				if id, err = intArg(args[1], "deployment id"); err != nil {
					return err
				}
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			res, err := c.Rollback(cmd.Context(), args[0], id)
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) {
				fmt.Fprintf(w, "Production of %s now serves deployment %d (commit %s): %s\n", args[0], res.Deployment.ID, format.ShortSHA(res.Deployment.CommitSHA), res.URL)
			})
			return nil
		},
	}
}

// ---- project registration and access ----

// projectAccessFlags are the access options of project create and project set. At most one of the two
// environments can be set to password mode per command, so one password source serves it.
type projectAccessFlags struct {
	production, preview string
	pw                  passwordFlags
}

func (f *projectAccessFlags) register(cmd *cobra.Command) {
	modes := strings.Join(apitypes.ConfiguredAccessModes, ", ")
	cmd.Flags().StringVar(&f.production, "production-access", "", "who can view production: "+modes)
	cmd.Flags().StringVar(&f.preview, "preview-access", "", "who can view previews by default: "+modes)
	_ = cmd.RegisterFlagCompletionFunc("production-access", accessModes)
	_ = cmd.RegisterFlagCompletionFunc("preview-access", accessModes)
	f.pw.register(cmd)
}

// updates turns the flags into the request fields. project names the project in prompts.
func (f *projectAccessFlags) updates(g *Globals, project string) (production, preview *apitypes.AccessUpdate, err error) {
	if f.production == apitypes.AccessPassword && f.preview == apitypes.AccessPassword {
		return nil, nil, apierr.New("one_password_target", "set one environment to password mode at a time").
			WithHint("Run the command once for --production-access and once for --preview-access.")
	}
	if f.pw.given() && f.production != apitypes.AccessPassword && f.preview != apitypes.AccessPassword {
		return nil, nil, apierr.New("password_not_allowed", "--password-stdin and --generate-password need --production-access password or --preview-access password")
	}
	if f.production != "" {
		pw := f.pw.forMode(f.production)
		if production, err = g.accessUpdate("production-access", f.production, "production of "+project, &pw); err != nil {
			return nil, nil, err
		}
	}
	if f.preview != "" {
		pw := f.pw.forMode(f.preview)
		if preview, err = g.accessUpdate("preview-access", f.preview, "the previews of "+project, &pw); err != nil {
			return nil, nil, err
		}
	}
	if production == nil && preview == nil && f.pw.plaintext != "" {
		return nil, nil, apierr.New("password_argument", "passwords aren't accepted as arguments")
	}
	return production, preview, nil
}

func printProjectWrite(w io.Writer, r apitypes.ProjectWriteResult, verb string) {
	fmt.Fprintf(w, "%s %s (%s).\n", verb, r.Name, r.RepoRef())
	fmt.Fprintf(w, "Production access:  %s\n", format.AccessLong(r.ProductionAccess))
	fmt.Fprintf(w, "Preview access:     %s\n", format.AccessLong(r.PreviewAccess))
	if r.ProductionPassword != "" {
		fmt.Fprint(w, "\nProduction password.")
		printGeneratedPassword(w, r.ProductionPassword)
	}
	if r.PreviewPassword != "" {
		fmt.Fprint(w, "\nPreview password.")
		printGeneratedPassword(w, r.PreviewPassword)
	}
	printAccessWarnings(w, r.ProductionAccess, r.PreviewAccess)
}

// generatedPassword is what --quiet prints: the one generated password, if any.
func generatedPassword(r apitypes.ProjectWriteResult) string {
	return r.ProductionPassword + r.PreviewPassword // at most one is set
}

func projectCreateCmd(g *Globals) *cobra.Command {
	var (
		req    apitypes.ProjectCreateRequest
		access projectAccessFlags
	)
	cmd := &cobra.Command{
		Use:     "create <host>/<owner>/<repo>",
		Aliases: []string{"register"},
		Short:   "Register a repository's project before its first deploy, e.g. to protect it from the first byte (repo admins)",
		Args:    cobra.MaximumNArgs(1),
		Example: "  git pages project create github.com/acme/docs --production-access public --preview-access private",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return missingArg(cmd, repoArg())
			}
			req.Repo = args[0]
			if err := explicitlyEmpty(cmd, "invalid_access_mode", "production-access", "preview-access"); err != nil {
				return err
			}
			var err error
			if req.ProductionAccess, req.PreviewAccess, err = access.updates(g, req.Repo); err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			r, err := c.CreateProject(cmd.Context(), req)
			if err != nil {
				return err
			}
			g.emitResult(r, generatedPassword(r), func(w io.Writer) { printProjectWrite(w, r, "Registered") })
			return nil
		},
	}
	cmd.Flags().StringVar(&req.Name, "name", "", "project name (default: derived from the repository, as on the first deploy)")
	cmd.Flags().StringVar(&req.ProductionBranch, "production-branch", "", "the only branch allowed to deploy production")
	access.register(cmd)
	return cmd
}

func projectSetCmd(g *Globals) *cobra.Command {
	var (
		branch string
		access projectAccessFlags
	)
	cmd := &cobra.Command{
		Use:   "set <project> [--production-branch <branch>] [--production-access <mode>] [--preview-access <mode>]",
		Short: "Change project settings and access (repo admins)",
		Long: `Change project settings and access.

Access modes: public (anyone), private (forge sign-in with repository read access), password (a
shared password) and inherit (follow the server default). Production and previews are set
independently; previews inherit the preview access unless a pull/merge request has its own
(git pages preview set).

` + passwordHelp,
		Example: "  git pages project set docs --production-access public --preview-access private\n" +
			"  git pages project set docs --preview-access password --generate-password",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := explicitlyEmpty(cmd, "invalid_access_mode", "production-access", "preview-access"); err != nil {
				return err
			}
			if branch == "" && access.production == "" && access.preview == "" {
				return apierr.New("nothing_to_set", "nothing to set").
					WithHint("Pass --production-branch, --production-access or --preview-access.")
			}
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.IsAdmin))
			if err != nil {
				return err
			}
			var patch apitypes.ProjectPatch
			if branch != "" {
				patch.ProductionBranch = &branch
			}
			if patch.ProductionAccess, patch.PreviewAccess, err = access.updates(g, args[0]); err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			r, err := c.PatchProject(cmd.Context(), args[0], patch)
			if err != nil {
				return err
			}
			g.emitResult(r, generatedPassword(r), func(w io.Writer) {
				if branch != "" {
					fmt.Fprintf(w, "%s: production branch is now %q\n", r.Name, r.ProductionBranch)
				}
				if patch.ProductionAccess != nil || patch.PreviewAccess != nil {
					printProjectWrite(w, r, "Updated")
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "production-branch", "", "the only branch allowed to deploy production")
	access.register(cmd)
	return cmd
}

func projectAccessCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "access <project>",
		Short: "Show who can view production, previews and each pull/merge request with its own access",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(nil))
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			a, err := c.Access(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out := projectAccessJSON{ProjectAccess: a, Overrides: a.Overrides}
			if out.Overrides == nil {
				out.Overrides = []apitypes.PreviewAccess{}
			}
			g.emit(out, func(w io.Writer) { printProjectAccess(w, a) })
			return nil
		},
	}
}

// projectAccessJSON is what project access --json prints: the API response plus the per-PR
// overrides the CLI fetched from the previews.
type projectAccessJSON struct {
	apitypes.ProjectAccess
	Overrides []apitypes.PreviewAccess `json:"overrides"`
}

func printProjectAccess(w io.Writer, a apitypes.ProjectAccess) {
	fmt.Fprintf(w, "Project:            %s\n", a.Project)
	if a.RepoPrivate != nil {
		fmt.Fprintf(w, "Repository is:      %s\n", format.RepoVisibility(*a.RepoPrivate))
	}
	fmt.Fprintf(w, "Production:         %s\n", format.AccessLong(&a.Production))
	fmt.Fprintf(w, "Previews (default): %s\n", format.AccessLong(&a.Previews))
	all := []*apitypes.EnvironmentAccess{&a.Production, &a.Previews}
	if len(a.Overrides) > 0 {
		fmt.Fprintln(w)
		rows := make([][]string, 0, len(a.Overrides))
		for i := range a.Overrides {
			o := &a.Overrides[i]
			state := "deployed"
			if o.Pending {
				state = "pending, expires " + format.DateP(o.PendingExpiresAt)
			}
			rows = append(rows, []string{format.PreviewName(o.Number), o.Effective, state, format.DateP(o.UpdatedAt)})
			all = append(all, &o.EnvironmentAccess)
		}
		table(w, "PREVIEW\tACCESS\tSTATE\tUPDATED", rows)
	}
	printAccessWarnings(w, all...)
}
