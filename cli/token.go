package cli

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/cli/internal/tokenscope"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// tokenRequestScopes reads --scope and --preview. Explicitly given flags must not be empty or zero, so
// a typo never falls back to a broader token: without --scope the token gets preview:deploy, without
// --preview it works for every preview.
func tokenRequestScopes(cmd *cobra.Command, scopes []string, req *apitypes.TokenCreateRequest) error {
	flags := cmd.Flags()
	if flags.Changed("allow-production") {
		return apierr.New("obsolete_production_flag", "--allow-production was removed").
			WithHint("Use --scope preview:deploy --scope production:deploy for the same rights.")
	}
	// An empty lifetime means "never" to the server; that has to be asked for by name.
	if err := explicitlyEmpty(cmd, "invalid_expiry", "expires"); err != nil {
		return err
	}
	req.Scopes = slices.Clone(apitypes.DefaultTokenScopes)
	if flags.Changed("scope") {
		var err error
		if req.Scopes, err = tokenscope.Parse(scopes); err != nil {
			return err
		}
	}
	if flags.Changed("preview") {
		return tokenscope.CheckPreview(req.Preview, req.Scopes)
	}
	return nil
}

func tokenCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Manage project tokens for CI deploys and automated reads (repo admins)"}
	var (
		req             apitypes.TokenCreateRequest
		scopes          []string
		allowProduction bool
	)
	create := &cobra.Command{
		Use:   "create <host>/<owner>/<repo> [--scope <scope>]... [--preview <n>]",
		Short: "Create a project token (default scope: preview:deploy)",
		Args:  cobra.MaximumNArgs(1),
		Long: `Create a project token. It is shown only once; with --quiet, only the token is printed.

Scopes (repeat --scope or separate them with commas):
  preview:deploy     deploy and delete previews (the default)
  preview:read       fetch protected previews
  production:deploy  deploy production
  production:read    fetch protected production

--preview <n> limits every preview operation to that pull/merge request and excludes production
scopes. To change a token's scopes, create a new one and revoke the old one.`,
		Example: "  git pages token create github.com/acme/docs --scope preview:deploy --scope production:deploy\n" +
			"  git pages token create github.com/acme/docs --scope preview:read --preview 42 --expires 7d",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := tokenRequestScopes(cmd, scopes, &req); err != nil {
				return err
			}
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
				fmt.Fprintf(w, "Project token %d for %s (%s; expires %s). It is shown only once:\n\n    %s\n\nUse it as FORGE_PAGES_TOKEN.",
					t.ID, t.Repo, format.TokenScopesLong(t), format.DateP(t.ExpiresAt), t.Token)
				if slices.Contains(t.Scopes, apitypes.ScopePreviewRead) || slices.Contains(t.Scopes, apitypes.ScopeProductionRead) {
					fmt.Fprint(w, " Send it only to the site's final hostname.")
				}
				fmt.Fprintln(w)
			})
			return nil
		},
	}
	create.Flags().StringSliceVar(&scopes, "scope", nil, "grant a scope (repeatable): "+strings.Join(apitypes.TokenScopes, ", "))
	create.Flags().Int64Var(&req.Preview, "preview", 0, "only for this pull/merge request number")
	create.Flags().StringVar(&req.Expires, "expires", api.DefaultTokenExpiry, `lifetime, e.g. 90d, or "never"`)
	create.Flags().StringVar(&req.Description, "description", "", "note shown in token list")
	create.Flags().BoolVar(&allowProduction, "allow-production", false, "removed: use --scope production:deploy")
	_ = create.Flags().MarkHidden("allow-production")
	_ = create.RegisterFlagCompletionFunc("scope", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return apitypes.TokenScopes, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.AddCommand(create)
	cmd.AddCommand(listCmd(g, projectList(list[apitypes.ProjectToken]{
		use: "list <project>", short: "List a repository's project tokens",
		header: "ID\tSCOPES\tCREATED\tEXPIRES\tLAST USED\tDESCRIPTION",
		row: func(t apitypes.ProjectToken) []string {
			return []string{
				strconv.FormatInt(t.ID, 10), format.TokenScopes(t), format.Date(t.CreatedAt),
				format.DateP(t.ExpiresAt), format.DateP(t.LastUsedAt), t.Description,
			}
		},
	}, projectArg(apitypes.Project.IsAdmin), (*api.Client).Tokens)))
	cmd.AddCommand(&cobra.Command{
		Use: "revoke <id>", Short: "Revoke a project token (without <id>: pick a project, then the token)", Args: cobra.MaximumNArgs(1),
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
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Revoked project token %d.\n", id) })
			return nil
		},
	})
	return cmd
}
