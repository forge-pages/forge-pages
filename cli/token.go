package cli

import (
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func tokenCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Manage deploy tokens for CI systems without OIDC (repo admins)"}
	var req apitypes.TokenCreateRequest
	create := &cobra.Command{
		Use: "create <host>/<owner>/<repo>", Short: "Create a deploy token (previews only unless --allow-production)", Args: cobra.MaximumNArgs(1),
		Long:    `Create a deploy token. It is shown only once; with --quiet, only the token is printed.`,
		Example: "  git pages token create github.com/acme/docs --expires 90d",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, repoArg())
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			t, err := c.CreateToken(cmd.Context(), args[0], req)
			if err != nil {
				return err
			}
			g.emitResult(t, t.Token, func(w io.Writer) {
				fmt.Fprintf(w, "Deploy token %d for %s (%s, expires %s). It is shown only once:\n\n    %s\n\nUse it as FORGE_PAGES_TOKEN in CI.\n",
					t.ID, t.Repo, format.TokenScopeLong(t.AllowProduction), format.DateP(t.ExpiresAt), t.Token)
			})
			return nil
		},
	}
	create.Flags().BoolVar(&req.AllowProduction, "allow-production", false, "also allow production deploys")
	create.Flags().StringVar(&req.Expires, "expires", api.DefaultTokenExpiry, `lifetime, e.g. 90d, or "never"`)
	create.Flags().StringVar(&req.Description, "description", "", "note shown in token list")
	cmd.AddCommand(create)
	cmd.AddCommand(listCmd(g, projectList(list[apitypes.DeployToken]{
		use: "list <project>", short: "List a repository's deploy tokens",
		header: "ID\tSCOPE\tCREATED\tEXPIRES\tLAST USED\tDESCRIPTION",
		row: func(t apitypes.DeployToken) []string {
			return []string{
				strconv.FormatInt(t.ID, 10), format.TokenScope(t.AllowProduction), format.Date(t.CreatedAt),
				format.DateP(t.ExpiresAt), format.DateP(t.LastUsedAt), t.Description,
			}
		},
	}, projectArg(apitypes.Project.IsAdmin), (*api.Client).Tokens)))
	cmd.AddCommand(&cobra.Command{
		Use: "revoke <id>", Short: "Revoke a deploy token (without <id>: pick a project, then the token)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				picked, err := g.resolveArgs(cmd, nil, projectArg(apitypes.Project.IsAdmin), tokenArg())
				if err != nil {
					return err
				}
				args = picked[1:]
			}
			id, err := intArg(args[0], "token id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if err := c.RevokeToken(cmd.Context(), id); err != nil {
				return err
			}
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Revoked deploy token %d.\n", id) })
			return nil
		},
	})
	return cmd
}
