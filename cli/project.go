package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func projectCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "List, inspect, configure and delete projects"}
	cmd.AddCommand(listCmd(g, list[apitypes.Project]{
		use: "list", short: "List projects you can read",
		fetch: func(ctx context.Context, c *api.Client, _ []string) ([]apitypes.Project, error) {
			return c.Projects(ctx)
		},
		header: "NAME\tREPO\tBRANCH\tPREVIEWS\tACCESS\tURL",
		row: func(p apitypes.Project) []string {
			row := []string{p.Name, p.RepoRef(), p.ProductionBranch, strconv.Itoa(p.Previews), p.Permission, p.URL}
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
	var branch string
	set := &cobra.Command{
		Use: "set <project> --production-branch <branch>", Short: "Change project settings (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if branch == "" {
				return errors.New("nothing to set; pass --production-branch")
			}
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.IsAdmin))
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			p, err := c.PatchProject(cmd.Context(), args[0], apitypes.ProjectPatch{ProductionBranch: &branch})
			if err != nil {
				return err
			}
			g.emit(p, func(w io.Writer) { fmt.Fprintf(w, "%s: production branch is now %q\n", p.Name, p.ProductionBranch) })
			return nil
		},
	}
	set.Flags().StringVar(&branch, "production-branch", "", "the only branch allowed to deploy production")
	cmd.AddCommand(set)
	var yes bool
	del := &cobra.Command{
		Use: "delete <project>", Short: "Delete a project, its deployments, previews and deploy tokens (repo admins)", Args: cobra.MaximumNArgs(1),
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
	fmt.Fprintf(w, "Your access:        %s\n", p.Permission)
	fmt.Fprintf(w, "Created:            %s\n", format.Date(p.CreatedAt))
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
