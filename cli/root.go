// Package cli implements the forge-pages command line: CI commands (deploy) and human commands
// (login, project, …). It talks to a forge-pages server over its HTTP API only. The binary ignores
// argv[0], so it behaves the same as `git pages`, `fp` and `forge-pages`.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/fpenv"
	"github.com/forge-pages/forge-pages/libs/version"
)

// Globals are the global flags.
type Globals struct {
	Server string
	JSON   bool
	Quiet  bool

	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string

	// Interactive overrides terminal detection for prompts (tests); Choose replaces the picker.
	Interactive *bool
	Choose      func(prompt string, choices []Choice) (string, error)
}

func (g *Globals) env(k string) string {
	return fpenv.Getenv(g.Getenv, k)
}

// printf prints human output unless --quiet or --json.
func (g *Globals) printf(format string, args ...any) {
	if g.Quiet || g.JSON {
		return
	}
	fmt.Fprintf(g.Stdout, format, args...)
}

// warnf prints to stderr unless --quiet.
func (g *Globals) warnf(format string, args ...any) {
	if g.Quiet {
		return
	}
	fmt.Fprintf(g.Stderr, "warning: "+format+"\n", args...)
}

func (g *Globals) emitJSON(v any) {
	enc := json.NewEncoder(g.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func (g *Globals) table(header string, rows [][]string) {
	tw := tabwriter.NewWriter(g.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

// NewRoot builds the command tree.
func NewRoot(g *Globals) *cobra.Command {
	if g.Stdout == nil {
		g.Stdout = os.Stdout
	}
	if g.Stderr == nil {
		g.Stderr = os.Stderr
	}
	root := &cobra.Command{
		Use:   "forge-pages",
		Short: "Static site hosting with previews for every pull request",
		Long: `forge-pages hosts static sites built by your forge's CI, with a preview for every pull request.

Invoke it as "git pages <command>" (git subcommand), "fp <command>" (optional short name)
or "forge-pages <command>". "git pages --help" opens the man page; "git pages help" prints this help.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// --version prints the same line as `version` (cobra only adds the flag when Version is set).
	root.Version = versionLine(version.Get())
	root.SetVersionTemplate("{{.Version}}\n")
	root.Flags().BoolP("version", "v", false, "print version information")
	root.PersistentFlags().StringVar(&g.Server, "server", "", "server URL (env FORGE_PAGES_SERVER; default: the server of the most recent login)")
	root.PersistentFlags().BoolVar(&g.JSON, "json", false, "machine-readable JSON output")
	root.PersistentFlags().BoolVarP(&g.Quiet, "quiet", "q", false, "only print errors (and the URL for deploy)")
	root.CompletionOptions.HiddenDefaultCmd = true

	root.AddGroup(&cobra.Group{ID: "ci", Title: "CI commands:"}, &cobra.Group{ID: "human", Title: "Commands for people:"},
		&cobra.Group{ID: "admin", Title: "Admin commands:"}, &cobra.Group{ID: "local", Title: "Local commands:"})

	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("ci", deployCmd(g))
	add("human", loginCmd(g), logoutCmd(g), linkCmd(g), unlinkCmd(g), whoamiCmd(g), namespaceCmd(g), projectCmd(g), previewCmd(g),
		deploymentCmd(g), rollbackCmd(g), tokenCmd(g), domainCmd(g), tuiCmd(g))
	add("admin", inviteCmd(g), userCmd(g))
	add("local", doctorCmd(g), aliasCmd(g), versionCmd(g))
	root.AddCommand(manCmd(root))
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute(args []string) int {
	g := &Globals{}
	root := NewRoot(g)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		printError(g, err)
		return 1
	}
	return 0
}

func printError(g *Globals, err error) {
	if g.JSON {
		e, ok := apierr.As(err)
		if !ok {
			e = &apierr.Error{Code: "error", Message: err.Error()}
		}
		enc := json.NewEncoder(g.Stderr)
		_ = enc.Encode(map[string]any{"error": e})
		return
	}
	var e *apierr.Error
	if errors.As(err, &e) {
		fmt.Fprintf(g.Stderr, "error: %s\n", e.Message)
		if e.Hint != "" {
			fmt.Fprintf(g.Stderr, "       %s\n", strings.ReplaceAll(e.Hint, "\n", "\n       "))
		}
		return
	}
	fmt.Fprintf(g.Stderr, "error: %s\n", err)
}
