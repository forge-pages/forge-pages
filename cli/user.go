package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func userCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "Manage accounts (admins)", Aliases: []string{"users"}}
	userAccessCmds(g, cmd)
	cmd.AddCommand(listCmd(g, list[apitypes.User]{
		use: "list", short: "List accounts and their forge identities",
		fetch: func(ctx context.Context, c *api.Client, _ []string, opts api.ListOptions) (api.List[apitypes.User], error) {
			return c.Users(ctx, opts)
		},
		header: "ID\tNAME\tROLE\tIDENTITIES\tPERSONAL NAMESPACES",
		row: func(u apitypes.User) []string {
			return []string{strconv.FormatInt(u.ID, 10), u.Name, u.Role, format.Identities(u.Identities), strings.Join(u.PersonalNamespaces, ", ")}
		},
	}))
	setRole := func(use, role, from, short string) *cobra.Command {
		return &cobra.Command{
			Use: use + " <id>", Short: short, Args: cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				args, err := g.resolveArgs(cmd, args, userArg(from))
				if err != nil {
					return err
				}
				id, err := intArg(args[0], "account id")
				if err != nil {
					return err
				}
				c, err := g.client(true)
				if err != nil {
					return err
				}
				acc, err := c.PatchUser(cmd.Context(), id, apitypes.UserPatch{Role: &role})
				if err != nil {
					return err
				}
				g.emit(acc, func(w io.Writer) { fmt.Fprintf(w, "%s is now %s.\n", acc.Name, role) })
				return nil
			},
		}
	}
	cmd.AddCommand(
		setRole("promote", apitypes.RoleAdmin, apitypes.RoleMember, "Make an account an admin"),
		setRole("demote", apitypes.RoleMember, apitypes.RoleAdmin, "Make an admin a regular member"))
	cmd.AddCommand(&cobra.Command{
		Use: "rename <id> <name>", Short: "Change an account's display name", Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && !g.interactive() {
				return missingArg(cmd, argPick{Name: "name"})
			}
			args, err := g.resolveArgs(cmd, args, userArg(""))
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "account id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if len(args) < 2 {
				name, err := g.prompts().line(fmt.Sprintf("New name for %s: ", accountName(cmd, c, id)))
				if err != nil {
					return err
				}
				args = append(args, name)
			}
			acc, err := c.PatchUser(cmd.Context(), id, apitypes.UserPatch{Name: &args[1]})
			if err != nil {
				return err
			}
			g.emit(acc, func(w io.Writer) { fmt.Fprintf(w, "Account %d is now named %q.\n", id, acc.Name) })
			return nil
		},
	})
	var yes bool
	rm := &cobra.Command{
		Use: "remove <id>", Short: "Remove an account (revokes its sessions and project tokens, disables its personal namespaces)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, userArg(""))
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "account id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			name := accountName(cmd, c, id)
			if !yes {
				impact, err := c.UserImpact(cmd.Context(), id, api.ListOptions{})
				if err != nil {
					return err
				}
				if err := g.confirm(false, fmt.Sprintf("Remove %s? %s", name, format.Impact(impact.Items))); err != nil {
					return err
				}
			}
			if err := c.RemoveUser(cmd.Context(), id); err != nil {
				return err
			}
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Removed %s.\n", name) })
			return nil
		},
	}
	rm.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(rm)
	return cmd
}
