package cli

import (
	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/tui"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

func tuiCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:     "tui",
		Aliases: []string{"ui"},
		Short:   "Browse and manage projects, previews, tokens and more in a full-screen terminal UI",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !g.interactive() {
				return apierr.BadRequest("not_a_terminal", "the TUI needs an interactive terminal").
					WithHint("Use the regular commands (e.g. `git pages project list`) in scripts and CI.")
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			return tui.Run(ctx, tui.Options{
				Client: c,
				Server: c.Server,
				Open:   func(u string) { openBrowser(ctx, u) },
			})
		},
	}
}
