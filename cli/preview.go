package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func previewCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "preview", Short: "List and delete PR previews"}
	cmd.AddCommand(listCmd(g, projectList(list[apitypes.Preview]{
		use: "list <project>", short: "List a project's previews",
		header: "PREVIEW\tURL\tUPDATED\tEXPIRES",
		row: func(p apitypes.Preview) []string {
			return []string{format.PreviewName(p.Number), p.URL, format.Date(p.UpdatedAt), format.Date(p.ExpiresAt)}
		},
	}, projectArg(nil), (*api.Client).Previews)))
	var token string
	del := &cobra.Command{
		Use:   "delete [<project> <n>]",
		Short: "Delete a preview (with no arguments inside CI: this PR's preview, like deploy --delete)",
		Args:  cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if env := cienv.Detect(g.Getenv); len(args) == 0 && env.Name != cienv.None {
				return runDeletePreview(cmd.Context(), g, env, ciOpts{token: token})
			}
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.CanWrite), previewArg())
			if err != nil {
				return err
			}
			n, err := intArg(strings.TrimPrefix(args[1], "pr-"), "preview number")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			res, err := c.DeletePreview(cmd.Context(), args[0], n)
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) {
				if res.Deleted {
					fmt.Fprintf(w, "Deleted preview %s of %s.\n", format.PreviewName(n), args[0])
				} else {
					fmt.Fprintf(w, "%s has no preview %s.\n", args[0], format.PreviewName(n))
				}
			})
			return nil
		},
	}
	del.Flags().StringVar(&token, "token", "", "deploy token (CI mode)")
	cmd.AddCommand(del)
	return cmd
}
