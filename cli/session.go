package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func sessionCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "session", Aliases: []string{"sessions"}, Short: "Manage your logins"}
	cmd.AddCommand(listCmd(g, list[wire.Session]{
		use: "list", short: "List active sessions", header: "ID\tCLIENT\tCURRENT\tCREATED\tLAST USED\tEXPIRES",
		fetch: func(ctx context.Context, c *api.Client, _ []string, opts api.ListOptions) (api.List[wire.Session], error) {
			return c.Sessions(ctx, opts)
		},
		row: func(s wire.Session) []string {
			return []string{s.Id, s.Client, fmt.Sprint(s.Current), format.Date(s.CreatedAt), format.Date(s.LastUsedAt), format.Date(s.ExpiresAt)}
		},
	}))
	cmd.AddCommand(&cobra.Command{Use: "revoke <id>", Args: cobra.MaximumNArgs(1), Short: "Revoke one session", RunE: func(cmd *cobra.Command, args []string) error {
		args, err := g.resolveArgs(cmd, args, sessionArg())
		if err != nil {
			return err
		}
		c, err := g.client(true)
		if err != nil {
			return err
		}
		if err := c.RevokeSession(cmd.Context(), args[0]); err != nil {
			return err
		}
		g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Revoked session %s.\n", args[0]) })
		return nil
	}})
	var yes bool
	others := &cobra.Command{Use: "revoke-others", Short: "Keep only this session", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		c, err := g.client(true)
		if err != nil {
			return err
		}
		if err = g.confirm(yes, "Revoke all other sessions?"); err != nil {
			return err
		}
		if err := c.RevokeOthers(cmd.Context()); err != nil {
			return err
		}
		g.emit(noContent, func(w io.Writer) { fmt.Fprintln(w, "Revoked every session except this one.") })
		return nil
	}}
	others.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	cmd.AddCommand(others)
	return cmd
}

// userAccessCmds adds the commands about what an account holds: its sessions and what its removal affects.
func userAccessCmds(g *Globals, cmd *cobra.Command) {
	cmd.AddCommand(listCmd(g, list[wire.Impact]{
		use: "impact <id>", short: "Preview account removal", picks: []argPick{userArg("")}, header: "KIND\tNAME\tACTION",
		fetch: func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[wire.Impact], error) {
			id, err := intArg(args[0], "account id")
			if err != nil {
				return api.List[wire.Impact]{}, err
			}
			return c.UserImpact(ctx, id, opts)
		},
		row: func(i wire.Impact) []string { return []string{string(i.Kind), i.Name, string(i.Action)} },
	}))
	var yes bool
	revoke := &cobra.Command{Use: "revoke-sessions <id>", Aliases: []string{"revoke-all"}, Short: "Revoke another account's sessions", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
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
		if err = g.confirm(yes, "Revoke every session for account "+args[0]+"?"); err != nil {
			return err
		}
		if err := c.RevokeAll(cmd.Context(), id); err != nil {
			return err
		}
		g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Revoked every session of account %d.\n", id) })
		return nil
	}}
	revoke.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	cmd.AddCommand(revoke)
}
