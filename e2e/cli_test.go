//go:build e2e

package e2e

import (
	"bytes"
	"testing"

	"github.com/forge-pages/forge-pages/internal/cli"
)

// runCLI runs the forge-pages CLI in-process with only the given environment.
func runCLI(t *testing.T, vars map[string]string, args ...string) (string, error) {
	t.Helper()
	if vars["XDG_CONFIG_HOME"] == "" {
		vars["XDG_CONFIG_HOME"] = t.TempDir()
	}
	var out bytes.Buffer
	root := cli.NewRoot(&cli.Globals{Stdout: &out, Stderr: &out, Getenv: func(k string) string { return vars[k] }})
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&out)
	err := root.Execute()
	return out.String(), err
}
