package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/fpenv"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/server"
)

// internalURL is the URL of a path on the running server's private listener. Commands that only
// ask the server must work without a valid config too, so one that doesn't load falls back to
// the listener's environment variable and default.
func internalURL(cfgPath, path string) (string, error) {
	listen := config.Defaults().InternalListen
	if cfg, err := config.Load(configPath(cfgPath)); err == nil {
		listen = cfg.InternalListen
	} else if v := fpenv.Getenv(nil, "FORGE_PAGES_INTERNAL_LISTEN"); v != "" {
		listen = v
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("internal_listen %q: %w", listen, err)
	}
	// A listener on all addresses is reached over loopback.
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
		if ip != nil && ip.To4() == nil {
			host = "::1"
		}
	}
	return "http://" + net.JoinHostPort(host, port) + path, nil
}

// getInternal fetches a URL of the running server. The caller closes the body.
func getInternal(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return resp, nil
}

func healthcheckCmd(cfgPath *string) *cobra.Command {
	var u string
	cmd := &cobra.Command{
		Use: "healthcheck", Short: "Probe the local server's /healthz (for container HEALTHCHECKs)",
		Long: `Probe /healthz on the running server's private listener (internal_listen). It reports whether the
server is alive, whatever the state of its certificates: see "tls status" for those.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if u == "" {
				u = fpenv.Getenv(nil, "FORGE_PAGES_HEALTHCHECK_URL")
			}
			if u == "" {
				var err error
				if u, err = internalURL(*cfgPath, server.HealthPath); err != nil {
					return err
				}
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			defer cancel()
			resp, err := getInternal(ctx, u)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		},
	}
	cmd.Flags().StringVar(&u, "url", "", "health URL (env FORGE_PAGES_HEALTHCHECK_URL, default /healthz on internal_listen)")
	return cmd
}

func tlsCmd(cfgPath *string, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{Use: "tls", Short: "Inspect the server's managed certificates", Args: cobra.NoArgs}
	cmd.AddCommand(tlsStatusCmd(cfgPath, stdout))
	return cmd
}

func tlsStatusCmd(cfgPath *string, stdout io.Writer) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use: "status", Short: "Show the certificates of the running server",
		Long: `Show the state, expiry and last error of every certificate the running server needs. The command
asks the server over its private listener (internal_listen), so it needs no login and works while the
API has no certificate. It changes nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			u, err := internalURL(*cfgPath, server.TLSStatusPath)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
			defer cancel()
			resp, err := getInternal(ctx, u)
			if err != nil {
				return fmt.Errorf("asking the running server: %w", err)
			}
			defer resp.Body.Close()
			var inv apitypes.TLSInventory
			if err := json.NewDecoder(resp.Body).Decode(&inv); err != nil {
				return fmt.Errorf("%s: %w", u, err)
			}
			if asJSON {
				enc := json.NewEncoder(stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(inv)
			}
			return printTLS(stdout, inv)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "machine-readable JSON output")
	return cmd
}

func printTLS(w io.Writer, inv apitypes.TLSInventory) error {
	if len(inv.Certificates) == 0 {
		_, err := fmt.Fprintln(w, "This server serves local HTTP and manages no certificates.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "HOSTNAME\tSTATE\tEXPIRES\tNEXT ATTEMPT")
	for _, c := range inv.Certificates {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", c.Hostname, strings.ReplaceAll(c.State, "_", " "), timestamp(c.ExpiresAt), timestamp(c.NextAttempt))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	// Errors are sentences, so they follow the table instead of widening it.
	for _, c := range inv.Certificates {
		if c.LastError != "" {
			fmt.Fprintf(w, "\n%s: %s\n", c.Hostname, c.LastError)
		}
		if c.RenewalError != "" {
			fmt.Fprintf(w, "\n%s: renewal failed: %s\n", c.Hostname, c.RenewalError)
		}
	}
	return nil
}

func timestamp(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}
