// Command forge-pages-server runs the forge-pages server: the API, static site serving by Host
// header and managed HTTPS. Its subcommands are for the operator on the server's host or
// container (backup, restore, tls status, healthcheck); all administration goes through the CLI and the API.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/libs/fpenv"
	"github.com/forge-pages/forge-pages/libs/version"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/managementui"
	"github.com/forge-pages/forge-pages/server/internal/server"
	"github.com/forge-pages/forge-pages/server/internal/viewerui"
)

func main() {
	root := newRoot(os.Stdout, os.Stderr)
	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", err)
		os.Exit(1)
	}
}

func newRoot(stdout, stderr io.Writer) *cobra.Command {
	var cfgPath string
	root := &cobra.Command{
		Use:   "forge-pages-server",
		Short: "Run the forge-pages server",
		Long: `Run the forge-pages server: the API, static site serving by Host header, and HTTPS with managed
certificates. Administration (invites, users, namespaces, projects) goes through the
forge-pages CLI on your machine.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(configPath(cfgPath))
			if err != nil {
				return err
			}
			log := server.NewLogger(cfg, stderr)
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			srv, err := server.New(ctx, cfg, log, server.Options{})
			if err != nil {
				return err
			}
			defer srv.Close()
			return srv.Run(ctx)
		},
	}
	root.PersistentFlags().StringVar(&cfgPath, "config", "", "server config file (env FORGE_PAGES_CONFIG, default "+config.DefaultPath+")")
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(backupCmd(&cfgPath, stdout), restoreCmd(&cfgPath, stdout), checkConfigCmd(&cfgPath, stdout), tlsCmd(&cfgPath, stdout), healthcheckCmd(&cfgPath), versionCmd(stdout))
	return root
}

func configPath(flag string) string {
	if flag != "" {
		return flag
	}
	if p := fpenv.Getenv(nil, "FORGE_PAGES_CONFIG"); p != "" {
		return p
	}
	if _, err := os.Stat(config.DefaultPath); err == nil {
		return config.DefaultPath
	}
	return "" // env-only configuration
}

func backupCmd(cfgPath *string, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "backup <dir>",
		Short: "Write a consistent snapshot (database + deployments) into <dir>",
		Long:  "Write a consistent snapshot into <dir>: forge-pages.db (SQLite VACUUM INTO) and deployments/. Safe to run while the server is running.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath(*cfgPath))
			if err != nil {
				return err
			}
			if err := server.Backup(cmd.Context(), cfg, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Backup written to %s\n", args[0])
			return nil
		},
	}
}

func restoreCmd(cfgPath *string, stdout io.Writer) *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "restore [--check] <snapshot-dir>",
		Short: "Replace the database and deployments with a snapshot made by backup",
		Long: `Replace the data dir's database and deployments/ with a snapshot made by backup, and clear
staging/. Stop the server first. The snapshot is validated before anything is changed and is left
untouched; the restored files are owned by the user running this command.

With --check, only validate the snapshot and print a summary. --check needs no server config and
writes nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if check {
				info, err := server.CheckSnapshot(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				fmt.Fprintf(stdout, "Snapshot %s is valid: %s\n", args[0], info)
				return nil
			}
			cfg, err := config.Load(configPath(*cfgPath))
			if err != nil {
				return err
			}
			info, err := server.Restore(cmd.Context(), cfg, args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Restored snapshot %s into %s: %s\n", args[0], cfg.DataDir, info)
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only validate the snapshot; write nothing")
	return cmd
}

func versionCmd(stdout io.Writer) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use: "version", Short: "Print version information", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			v := version.Get()
			if asJSON {
				enc := json.NewEncoder(stdout)
				enc.SetIndent("", "  ")
				// viewer_ui tells release checks that the viewer sign-in UI is embedded.
				return enc.Encode(struct {
					version.Info
					ViewerUI     bool `json:"viewer_ui"`
					ManagementUI bool `json:"management_ui"`
				}{v, viewerui.Built(), managementui.Built()})
			}
			fmt.Fprintf(stdout, "forge-pages-server %s", v.Version)
			if v.Commit != "" {
				fmt.Fprintf(stdout, " (%.10s)", v.Commit)
			}
			if v.Devseed {
				fmt.Fprint(stdout, " [devseed]")
			}
			if !viewerui.Built() {
				fmt.Fprint(stdout, " [no viewer UI]")
			}
			if !managementui.Built() {
				fmt.Fprint(stdout, " [no management UI]")
			}
			fmt.Fprintln(stdout)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "machine-readable JSON output")
	return cmd
}
