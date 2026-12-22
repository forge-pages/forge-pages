package cli

import (
	"cmp"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func tlsCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "tls", Short: "Inspect and retry the server's TLS certificates (admins)"}
	var opts api.ListOptions
	status := &cobra.Command{
		Use: "status", Short: "List the server's certificates, their expiry and any problems", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := g.client(true)
			if err != nil {
				return err
			}
			if err := validateList(cmd, opts); err != nil {
				return err
			}
			certs, err := c.TLS(cmd.Context(), opts)
			if err != nil {
				return err
			}
			inv := apitypes.TLSInventory{Certificates: certs.Items}
			g.emit(inv, func(w io.Writer) { printTLS(w, inv) })
			return nil
		},
	}
	listFlags(status, &opts)
	cmd.AddCommand(status)
	cmd.AddCommand(&cobra.Command{
		Use: "retry [hostname]", Short: "Try to provision a certificate now",
		Long: `Try to provision a certificate now, without waiting for the server's next attempt. The limits and
retry times of the certificate authority still apply, and a healthy certificate isn't reissued.

Without a hostname, pick one from a list, with failed and pending ones first. Quote wildcard names in shells.`,
		Example: "  git pages tls retry '*.docs.pages.example.com'",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, certificateArg())
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			st, err := c.RetryTLS(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			g.emit(st, func(w io.Writer) { fmt.Fprintln(w, format.TLSRetryMessage(st)) })
			return nil
		},
	})
	return cmd
}

func printTLS(w io.Writer, inv apitypes.TLSInventory) {
	if len(inv.Certificates) == 0 {
		fmt.Fprintln(w, "This server manages no certificates.")
		return
	}
	var rows [][]string
	for _, s := range inv.Certificates { // in the server's order: those needing attention first by default
		rows = append(rows, []string{s.Hostname, cmp.Or(s.Project, "-"), format.TLSState(s), format.DateP(s.ExpiresAt), format.DateP(s.NextAttempt), format.TLSProblem(s)})
	}
	table(w, "HOSTNAME\tPROJECT\tSTATE\tEXPIRES\tNEXT ATTEMPT\tPROBLEM", rows)
}

// certificateArg picks a certificate name, those needing attention first.
func certificateArg() argPick {
	return argPick{
		Name: "hostname",
		Hint: "List the names with: git pages tls status (quote wildcards in shells)",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			certs, err := c.TLS(cmd.Context(), api.ListOptions{})
			var out []Choice
			for _, s := range certs.Items {
				out = append(out, Choice{Value: s.Hostname, Label: format.TLSSummary(s)})
			}
			return out, err
		},
	}
}
