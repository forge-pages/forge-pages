package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// checkConfigCmd lets fp-infra setup validate server.yml and its environment before the first start.
func checkConfigCmd(cfgPath *string, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "check-config",
		Short: "Validate the server config and exit",
		Long:  "Validate the server config with its environment overrides and secrets. Contacts no other service and writes nothing.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := config.Load(configPath(*cfgPath))
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Configuration is valid: %s, sites under *.%s\n", cfg.PublicURL, cfg.BaseDomain)
			return nil
		},
	}
}
