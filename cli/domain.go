package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func domainCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "domain", Short: "Custom domain status and verification"}
	show := func(pick argPick, get func(*api.Client, context.Context, string) (apitypes.DomainStatus, error)) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, pick)
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			st, err := get(c, cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(st, func(w io.Writer) { printDomain(w, st) })
			return nil
		}
	}
	cmd.AddCommand(&cobra.Command{
		Use: "status <project>", Short: "Show the custom domain's verification state", Args: cobra.MaximumNArgs(1),
		RunE: show(projectArg(nil), (*api.Client).Domain),
	})
	cmd.AddCommand(&cobra.Command{
		Use: "recheck <project>", Short: "Check DNS now (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: show(projectArg(apitypes.Project.IsAdmin), (*api.Client).RecheckDomain),
	})
	return cmd
}

func printDomain(w io.Writer, st apitypes.DomainStatus) {
	d := st.Domain
	switch {
	case d == nil:
		fmt.Fprintf(w, "%s has no custom domain. Set `domain:` in forge-pages.yml and deploy production.\n", st.Project)
	case d.Verified:
		fmt.Fprintf(w, "%s: %s is verified.\n", st.Project, d.Domain)
	default:
		fmt.Fprintf(w, "%s: %s is NOT verified: %s\n\nAdd the TXT record %s = %q.\nPoint %s to %s with a CNAME, or use A/AAAA records for this server.\n",
			st.Project, d.Domain, d.LastError, d.TXTRecord, d.TXTValue, d.Domain, d.CNAMETarget)
	}
}
