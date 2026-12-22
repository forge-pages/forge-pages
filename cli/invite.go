package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func inviteCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "invite", Short: "Create, list and revoke invites (admins)"}
	var req apitypes.InviteCreateRequest
	create := &cobra.Command{
		Use: "create", Short: "Create a single-use invite code to hand over out-of-band", Args: cobra.NoArgs,
		Long: `Create a single-use invite code. It is shown only once; with --quiet, only the code is printed.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := g.client(true)
			if err != nil {
				return err
			}
			inv, err := c.CreateInvite(cmd.Context(), req)
			if err != nil {
				return err
			}
			g.emitResult(inv, inv.Code, func(w io.Writer) {
				fmt.Fprintf(w, "Invite %d (%s, expires %s). Send this to the new person:\n\n    %s\n",
					inv.ID, inv.Role, format.Date(inv.ExpiresAt), inviteCommand(c.Server(), inv.Code))
				if inv.BrowserURL != "" {
					fmt.Fprintf(w, "\nOr they open this link to join in a browser:\n\n    %s\n", inv.BrowserURL)
				}
			})
			return nil
		},
	}
	create.Flags().StringVar(&req.Expires, "expires", api.DefaultInviteExpiry, "lifetime, e.g. 7d")
	create.Flags().BoolVar(&req.Admin, "admin", false, "the new account becomes an admin")
	cmd.AddCommand(create)
	cmd.AddCommand(listCmd(g, list[apitypes.Invite]{
		use: "list", short: "List invites",
		fetch: func(ctx context.Context, c *api.Client, _ []string, opts api.ListOptions) (api.List[apitypes.Invite], error) {
			return c.Invites(ctx, opts)
		},
		header: "ID\tROLE\tSTATUS\tEXPIRES\tCREATED BY\tREDEEMED BY",
		row: func(i apitypes.Invite) []string {
			return []string{
				strconv.FormatInt(i.ID, 10), i.Role, i.Status, format.Date(i.ExpiresAt),
				format.AccountLabel(i.CreatedBy, i.CreatedByName), format.AccountLabel(i.RedeemedBy, i.RedeemedByName),
			}
		},
	}))
	cmd.AddCommand(&cobra.Command{
		Use: "revoke <id>", Short: "Revoke an invite", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, inviteArg())
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "invite id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if err := c.RevokeInvite(cmd.Context(), id); err != nil {
				return err
			}
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Revoked invite %d.\n", id) })
			return nil
		},
	})
	return cmd
}

// inviteCommand is what the invited person runs.
func inviteCommand(server, code string) string {
	return "git pages login --server " + server + " --invite " + code
}
