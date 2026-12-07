package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func namespaceCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "namespace", Short: "List, enable, join, leave and disable namespaces (forge users, orgs, groups)", Aliases: []string{"ns"}}
	cmd.AddCommand(listCmd(g, list[apitypes.Namespace]{
		use: "list", short: "List enabled namespaces and their members",
		fetch: func(ctx context.Context, c *api.Client, _ []string) ([]apitypes.Namespace, error) {
			return c.Namespaces(ctx)
		},
		header: "NAMESPACE\tKIND\tMEMBERS\tENABLED BY\tENABLED",
		row: func(n apitypes.Namespace) []string {
			return []string{n.Namespace, n.Kind, format.Members(n), format.AccountLabel(n.EnabledBy, n.EnabledByName), format.Date(n.EnabledAt)}
		},
	}))
	cmd.AddCommand(&cobra.Command{
		Use: "enable <host>/<path>", Short: "Enable an org/group you own or administer on the forge, or join it if it's enabled already", Args: cobra.MaximumNArgs(1),
		Example: "  git pages namespace enable github.com/acme\n  git pages namespace enable gitlab.com/acme/web",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, argPick{Name: "namespace", Hint: "Pass the forge org/group, e.g. github.com/acme (personal namespaces are enabled when you log in)"})
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			n, err := c.EnableNamespace(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(n, func(w io.Writer) { lines(w, format.EnableMessage(n)) })
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "leave <host>/<path>", Short: "End your identities' membership of an org/group (the last member leaving orphans it)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, namespaceArg())
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			res, err := c.LeaveNamespace(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) { lines(w, format.MembershipMessage("Left "+res.Namespace+".", res)) })
			return nil
		},
	})
	var del, yes bool
	disable := &cobra.Command{
		Use: "disable <host>/<path>", Short: "Disable a namespace (blocks new deploys; sites keep serving unless --delete-projects)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, namespaceArg())
			if err != nil {
				return err
			}
			if del {
				if err := g.confirm(yes, fmt.Sprintf("Delete every project of %s?", args[0])); err != nil {
					return err
				}
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			res, err := c.DisableNamespace(cmd.Context(), args[0], del)
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) {
				if del {
					fmt.Fprintf(w, "Disabled %s. Deleted %d project(s).\n", args[0], res.DeletedProjects)
				} else {
					fmt.Fprintf(w, "Disabled %s.\n", args[0])
				}
			})
			return nil
		},
	}
	disable.Flags().BoolVar(&del, "delete-projects", false, "also delete the namespace's projects")
	disable.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(disable)
	cmd.AddCommand(namespaceMemberCmd(g))
	return cmd
}

func namespaceMemberCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage namespace members (admins)", Aliases: []string{"members"}}
	cmd.AddCommand(&cobra.Command{
		Use: "remove <host>/<path> <host>/<username>", Short: "Remove a member identity from a namespace (admins)", Args: cobra.MaximumNArgs(2),
		Example: "  git pages namespace member remove github.com/acme github.com/alice-work",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, namespaceArg(), memberArg())
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			res, err := c.RemoveMember(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) {
				lines(w, format.MembershipMessage("Removed "+args[1]+" from "+res.Namespace+".", res))
			})
			return nil
		},
	})
	return cmd
}
