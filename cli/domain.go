package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func domainCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "domain", Short: "Custom domain status and verification"}
	// show runs get and prints its result; status adds when each domain was last checked and how
	// to check again, since it shows a stored result rather than a fresh check.
	show := func(pick argPick, status bool, get func(*api.Client, context.Context, []string) (apitypes.DomainStatus, error)) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, pick)
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			st, err := get(c, cmd.Context(), args)
			if err != nil {
				return err
			}
			g.emit(st, func(w io.Writer) { printDomains(w, st, status) })
			return nil
		}
	}
	cmd.AddCommand(&cobra.Command{
		Use: "status <project>", Short: "Show the custom domains' TLS status and their state from the last DNS check", Args: cobra.MaximumNArgs(1),
		RunE: show(projectArg(nil), true, func(c *api.Client, ctx context.Context, args []string) (apitypes.DomainStatus, error) {
			return c.Domain(ctx, args[0])
		}),
	})
	cmd.AddCommand(&cobra.Command{
		Use: "recheck <project> [domain]", Short: "Check DNS now, for one domain or all (repo admins)", Args: cobra.MaximumNArgs(2),
		RunE: show(projectArg(apitypes.Project.IsAdmin), false, func(c *api.Client, ctx context.Context, args []string) (apitypes.DomainStatus, error) {
			domain := ""
			if len(args) > 1 {
				domain = args[1]
			}
			return c.RecheckDomain(ctx, args[0], domain)
		}),
	})
	return cmd
}

// printDomainTLS prints a domain's certificate status, apart from its DNS verification.
func printDomainTLS(w io.Writer, d apitypes.Domain) {
	if s := format.DomainTLS(d); s != "" {
		fmt.Fprintf(w, "  TLS: %s.\n", s)
	}
}

// printDomains prints each domain's state, the DNS records it still needs and its TLS status. With
// status, it also says when each was last checked and, while any need attention, how to check again.
func printDomains(w io.Writer, st apitypes.DomainStatus, status bool) {
	if len(st.Domains) == 0 {
		fmt.Fprintf(w, "%s has no custom domain. Set `domains:` in forge-pages.yml and deploy production.\n", st.Project)
		return
	}
	pending := false
	for _, d := range st.Domains {
		name := d.Domain
		if d.Primary {
			name += " (primary)"
		}
		state := "is " + format.DomainVerification(d)
		if status {
			state += " (" + format.DomainChecked(d) + ")"
		}
		if d.Verified && d.FailingSince == nil {
			fmt.Fprintf(w, "%s: %s %s.\n", st.Project, name, state)
			printDomainTLS(w, d)
			continue
		}
		pending = true
		if d.LastError != "" {
			state += ": " + d.LastError
		}
		fmt.Fprintf(w, "%s: %s %s.\n", st.Project, name, state)
		for _, step := range format.DomainSteps(d, st.ServerAddresses) {
			fmt.Fprintf(w, "  %s\n", step)
		}
		printDomainTLS(w, d)
	}
	if status && pending {
		fmt.Fprintf(w, "\nAfter changing DNS records, run `git pages domain recheck %s` to check them again.\n", st.Project)
	}
}
