package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func previewCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "preview", Short: "List, protect and delete PR previews"}
	cmd.AddCommand(listCmd(g, projectList(list[apitypes.Preview]{
		use: "list <project>", short: "List a project's previews",
		header: "PREVIEW\tACCESS\tURL\tUPDATED\tEXPIRES",
		row: func(p apitypes.Preview) []string {
			return []string{format.PreviewName(p.Number), format.Access(p.Access), p.URL, format.Date(p.UpdatedAt), format.Date(p.ExpiresAt)}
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
	del.Flags().StringVar(&token, "token", "", "project token (CI mode)")
	cmd.AddCommand(del, previewSetCmd(g))
	return cmd
}

func previewSetCmd(g *Globals) *cobra.Command {
	var (
		mode string
		pw   passwordFlags
	)
	cmd := &cobra.Command{
		Use:   "set <project> <n> --access <mode>",
		Short: "Set who can view one pull/merge request's preview, also before it deploys (repo writers)",
		Long: `Set who can view one pull/merge request's preview: public, private, password, or inherit to
drop the override and follow the project's preview access again. It works before the first
deployment of the pull/merge request; such a pending setting expires with the preview TTL.

Password mode prompts twice for the password without echo. Use --password-stdin to read it from
standard input, or --generate-password for a three-word passphrase that is shown once. Setting
password mode again rotates the password and signs out everyone who used the old one.`,
		Example: "  git pages preview set docs 42 --access password --generate-password\n" +
			"  git pages preview set docs 42 --access inherit",
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if mode == "" {
				return apierr.New("missing_access", "--access is required").
					WithHint("One of: %s", strings.Join(apitypes.ConfiguredAccessModes, ", "))
			}
			if err := accessModeFlag("access", mode); err != nil {
				return err
			}
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.CanWrite), previewArg())
			if err != nil {
				return err
			}
			n, err := intArg(strings.TrimPrefix(args[1], "pr-"), "preview number")
			if err != nil {
				return err
			}
			target := fmt.Sprintf("%s of %s", format.PreviewName(n), args[0])
			u, err := g.accessUpdate("access", mode, target, &pw)
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			r, err := c.SetPreviewAccess(cmd.Context(), args[0], n, *u)
			if err != nil {
				return err
			}
			g.emitResult(r, r.GeneratedPassword, func(w io.Writer) { printAccessResult(w, target, r) })
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "access", "", "who can view it: "+strings.Join(apitypes.ConfiguredAccessModes, ", "))
	_ = cmd.RegisterFlagCompletionFunc("access", accessModes)
	pw.register(cmd)
	return cmd
}
