// Package cli implements the forge-pages command line: CI commands (deploy) and human commands
// (login, project, …). It talks to a forge-pages server over its HTTP API only (cli/internal/api).
// The binary ignores argv[0], so it behaves the same as `git pages`, `fp` and `forge-pages`.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/fpenv"
	"github.com/forge-pages/forge-pages/libs/version"
)

// Globals are the global flags, the process environment a command runs in, and what one run
// loads once (the stored credentials).
type Globals struct {
	Server string
	JSON   bool
	Quiet  bool

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string

	// Choose replaces the terminal picker for missing arguments. Setting it also makes prompts
	// available without a terminal (tests).
	Choose func(prompt string, choices []Choice) (string, error)
	// ReadSecret replaces reading a password without echo from the terminal (tests).
	ReadSecret func(prompt string) (string, error)

	creds  *session
	prompt *prompter
}

func (g *Globals) env(k string) string {
	return fpenv.Getenv(g.Getenv, k)
}

// NewRoot builds the command tree.
func NewRoot(g *Globals) *cobra.Command {
	if g.Stdin == nil {
		g.Stdin = os.Stdin
	}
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
	root.PersistentFlags().BoolVarP(&g.Quiet, "quiet", "q", false, "only print errors and essential results (the deploy URL, a new token or invite code)")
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
	add("human", sessionCmd(g), loginCmd(g), logoutCmd(g), linkCmd(g), unlinkCmd(g), whoamiCmd(g), namespaceCmd(g), projectCmd(g), previewCmd(g),
		deploymentCmd(g), rollbackCmd(g), tokenCmd(g), domainCmd(g), tuiCmd(g))
	add("admin", inviteCmd(g), userCmd(g), tlsCmd(g))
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
		_ = enc.Encode(apitypes.ErrorResponse{Error: *e})
		return
	}
	// An error may name a file that someone else named.
	var e *apierr.Error
	if errors.As(err, &e) {
		fmt.Fprintf(g.Stderr, "error: %s\n", format.PrintableText(e.Message))
		if e.Hint != "" {
			fmt.Fprintf(g.Stderr, "       %s\n", strings.ReplaceAll(format.PrintableText(e.Hint), "\n", "\n       "))
		}
		return
	}
	fmt.Fprintf(g.Stderr, "error: %s\n", format.PrintableText(err.Error()))
}
