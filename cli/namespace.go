package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func namespaceCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "namespace", Short: "List, enable, join, leave and disable namespaces (forge users, orgs, groups)", Aliases: []string{"ns"}}
	cmd.AddCommand(listCmd(g, list[apitypes.Namespace]{
		use: "list", short: "List enabled namespaces and their members",
		fetch: func(ctx context.Context, c *api.Client, _ []string, opts api.ListOptions) (api.List[apitypes.Namespace], error) {
			return c.Namespaces(ctx, opts)
		},
		header: "NAMESPACE\tKIND\tMEMBERS\tENABLED BY\tENABLED",
		row: func(n apitypes.Namespace) []string {
			return []string{n.Namespace, n.Kind, format.Members(n), format.AccountLabel(n.EnabledBy, n.EnabledByName), format.Date(n.EnabledAt)}
		},
	}))
	cmd.AddCommand(&cobra.Command{
		Use: "show <host>/<path>", Short: "Show an enabled namespace and whether you may disable it", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, namespaceArg())
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			n, err := c.Namespace(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(n, func(w io.Writer) {
				fmt.Fprintf(w, "Namespace:   %s\n", n.Namespace)
				fmt.Fprintf(w, "Kind:        %s\n", n.Kind)
				fmt.Fprintf(w, "Members:     %s\n", format.Members(n))
				fmt.Fprintf(w, "Enabled by:  %s\n", format.AccountLabel(n.EnabledBy, n.EnabledByName))
				fmt.Fprintf(w, "Enabled:     %s\n", format.Date(n.EnabledAt))
				if n.Capabilities.Delete {
					fmt.Fprintf(w, "You can disable it: git pages namespace disable %s\n", n.Namespace)
				}
			})
			return nil
		},
	})
	var identity string
	enable := &cobra.Command{
		Use: "enable <host>/<path>", Short: "Enable an org/group you own or administer on the forge, or join it if it's enabled already", Args: cobra.MaximumNArgs(1),
		Example: "  git pages namespace enable github.com/acme\n  git pages namespace enable gitlab.com/acme/web --identity gitlab.com/alice-work",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, argPick{Name: "namespace", Hint: "Pass the forge org/group, e.g. github.com/acme (personal namespaces are enabled when you log in)"})
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			n, err := c.EnableNamespace(cmd.Context(), args[0], identity)
			if err != nil {
				return err
			}
			g.emit(n, func(w io.Writer) { lines(w, format.EnableMessage(n)) })
			return nil
		},
	}
	enable.Flags().StringVar(&identity, "identity", "", "join with only this linked owner identity, as <host>/<username> (default: every linked identity that owns it)")
	cmd.AddCommand(enable)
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
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if del && !yes {
				impact, err := c.NamespaceImpact(cmd.Context(), args[0], api.ListOptions{})
				if err != nil {
					return err
				}
				if err := g.confirm(false, deletionQuestion(args[0], impact.Items)); err != nil {
					return err
				}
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
	cmd.AddCommand(listCmd(g, list[wire.Impact]{
		use: "impact <host>/<path>", short: "Preview what disabling a namespace with --delete-projects affects (projects you can see)",
		picks: []argPick{namespaceArg()}, header: "KIND\tNAME\tACTION",
		fetch: func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[wire.Impact], error) {
			return c.NamespaceImpact(ctx, args[0], opts)
		},
		row: func(i wire.Impact) []string { return []string{string(i.Kind), i.Name, string(i.Action)} },
	}))
	cmd.AddCommand(namespaceMemberCmd(g))
	return cmd
}

// deletionQuestion asks to confirm a cascading namespace deletion, naming the affected projects.
func deletionQuestion(ns string, impact []wire.Impact) string {
	var names []string
	for _, i := range impact {
		if i.Kind == wire.ImpactKindProject {
			names = append(names, i.Name)
		}
	}
	if len(names) == 0 {
		return fmt.Sprintf("Disable %s? You can see none of its projects; any others are deleted too.", ns)
	}
	return fmt.Sprintf("Disable %s and delete %d project(s) you can see (%s), with any others in it?", ns, len(names), strings.Join(names, ", "))
}

func namespaceMemberCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "List namespace members and remove them (admins)", Aliases: []string{"members"}}
	cmd.AddCommand(listCmd(g, list[apitypes.NamespaceMember]{
		use: "list <host>/<path>", short: "List a namespace's member identities and whether they still own it",
		picks: []argPick{namespaceArg()}, header: "IDENTITY\tACCOUNT\tSTATUS\tJOINED",
		fetch: func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[apitypes.NamespaceMember], error) {
			return c.Members(ctx, strings.Trim(args[0], "/"), opts)
		},
		row: func(m apitypes.NamespaceMember) []string {
			return []string{m.Identity, format.AccountLabel(&m.AccountID, m.AccountName), cmp.Or(format.MemberFlag(m), m.Status), format.Date(m.JoinedAt)}
		},
	}))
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
