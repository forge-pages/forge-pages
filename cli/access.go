package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// passwordFlags are how a command gets the password of the one environment it sets to password mode.
// Passwords are never accepted as arguments: they end up in shell history and process listings.
type passwordFlags struct {
	stdin     bool
	generate  bool
	plaintext string // a rejected --password value
}

// passwordHelp explains the password flags in the help of the commands that take them.
const passwordHelp = `Password mode prompts twice for the password without echo. Use --password-stdin to read it from
standard input, or --generate-password for a three-word passphrase that is shown once. Setting
password mode again rotates the password and signs out everyone who used the old one.`

// forMode returns the flags that apply to an environment set to mode: all of them in password mode,
// otherwise only a rejected --password value, which is reported whatever the mode.
func (f passwordFlags) forMode(mode string) passwordFlags {
	if mode == apitypes.AccessPassword {
		return f
	}
	return passwordFlags{plaintext: f.plaintext}
}

func (f *passwordFlags) register(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&f.stdin, "password-stdin", false, "read the password from standard input")
	cmd.Flags().BoolVar(&f.generate, "generate-password", false, "let the server generate a three-word password, shown once")
	cmd.Flags().StringVar(&f.plaintext, "password", "", "rejected: use --password-stdin or the prompt")
	_ = cmd.Flags().MarkHidden("password")
}

func (f *passwordFlags) given() bool { return f.stdin || f.generate }

// explicitlyEmpty rejects string flags that were given but empty ("--preview-access="): they would
// otherwise read as "not given" and fall back to a server default, which may be broader.
func explicitlyEmpty(cmd *cobra.Command, code string, names ...string) error {
	for _, name := range names {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed && strings.TrimSpace(f.Value.String()) == "" {
			return apierr.New(code, "--%s is empty", name).WithHint("Leave the flag out to keep the default.")
		}
	}
	return nil
}

// accessModeFlag validates a --*-access value. Empty means "not given".
func accessModeFlag(flag, mode string) error {
	if mode == "" || apitypes.ValidAccessMode(mode) {
		return nil
	}
	return apierr.New("invalid_access_mode", "--%s must be one of %s, not %q", flag, strings.Join(apitypes.ConfiguredAccessModes, ", "), mode)
}

// accessUpdate builds the update for one environment. target names it in prompts ("PR 42 of docs").
func (g *Globals) accessUpdate(flag, mode, target string, pw *passwordFlags) (*apitypes.AccessUpdate, error) {
	if err := accessModeFlag(flag, mode); err != nil {
		return nil, err
	}
	if pw.plaintext != "" {
		return nil, apierr.New("password_argument", "passwords aren't accepted as arguments").
			WithHint("Use --password-stdin, --generate-password, or omit both to be prompted.")
	}
	if pw.stdin && pw.generate {
		return nil, apierr.New("conflicting_password_sources", "--password-stdin and --generate-password can't be combined")
	}
	u := &apitypes.AccessUpdate{Mode: mode}
	if mode != apitypes.AccessPassword {
		if pw.given() {
			return nil, apierr.New("password_not_allowed", "--password-stdin and --generate-password only apply to --%s password", flag)
		}
		return u, nil
	}
	switch {
	case pw.generate:
		u.GeneratePassword = true
	case pw.stdin:
		p, err := readPasswordStdin(g.Stdin)
		if err != nil {
			return nil, err
		}
		u.Password = p
	case g.interactive():
		p, err := g.promptNewPassword(target)
		if err != nil {
			return nil, err
		}
		u.Password = p
	default:
		return nil, apierr.New("password_required", "--%s password needs a password", flag).
			WithHint("Pass --generate-password, or --password-stdin with the password on standard input.")
	}
	if u.Password != "" {
		if err := checkPassword(u.Password); err != nil {
			return nil, err
		}
	}
	return u, nil
}

func checkPassword(p string) error {
	if e := apitypes.CheckPasswordLength(p); e != nil {
		if e.Code == "password_too_short" {
			return e.WithHint("Or use --generate-password for a three-word passphrase.")
		}
		return e
	}
	return nil
}

// readPasswordStdin reads the whole input; one trailing line break (as from echo) is not part of it.
func readPasswordStdin(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, apitypes.MaxPasswordBytes+3))
	if err != nil {
		return "", fmt.Errorf("reading the password: %w", err)
	}
	b = bytes.TrimSuffix(b, []byte("\n"))
	b = bytes.TrimSuffix(b, []byte("\r"))
	if len(b) == 0 {
		return "", apierr.New("password_required", "standard input held no password")
	}
	return string(b), nil
}

// promptNewPassword asks twice without echo.
func (g *Globals) promptNewPassword(target string) (string, error) {
	p, err := g.readSecret(fmt.Sprintf("New password for %s: ", target))
	if err != nil {
		return "", err
	}
	if err := checkPassword(p); err != nil {
		return "", err
	}
	again, err := g.readSecret("Repeat the password: ")
	if err != nil {
		return "", err
	}
	if again != p {
		return "", apierr.New("password_mismatch", "the passwords don't match")
	}
	return p, nil
}

// readSecret reads one line without echo. An empty answer or end of input cancels.
func (g *Globals) readSecret(prompt string) (string, error) {
	if g.ReadSecret != nil {
		return g.ReadSecret(prompt)
	}
	in, ok := g.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(in.Fd())) {
		return "", apierr.New("not_a_terminal", "can't prompt for a password without a terminal").
			WithHint("Use --password-stdin or --generate-password.")
	}
	fd := int(in.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	// Ctrl-C would leave the terminal without echo: restore it before the process ends.
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	done := make(chan struct{})
	go func() {
		select {
		case <-interrupted:
			_ = term.Restore(fd, state)
			fmt.Fprintln(g.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	defer func() { signal.Stop(interrupted); close(done) }()

	fmt.Fprint(g.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(g.Stderr)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return "", errAborted
		}
		return "", fmt.Errorf("reading the password: %w", err)
	}
	if len(b) == 0 {
		return "", errAborted
	}
	return string(b), nil
}

// printAccessResult shows one environment's new access, with a generated password once.
func printAccessResult(w io.Writer, target string, r apitypes.AccessResult) {
	fmt.Fprintf(w, "%s: %s\n", target, format.AccessLong(&r.Access))
	if r.GeneratedPassword != "" {
		printGeneratedPassword(w, r.GeneratedPassword)
	}
	printAccessWarnings(w, &r.Access)
}

func printGeneratedPassword(w io.Writer, password string) {
	fmt.Fprintf(w, "\nThe password is shown only once:\n\n    %s\n\nShare it privately; anyone who knows it can view the site.\n", password)
}

func printAccessWarnings(w io.Writer, as ...*apitypes.EnvironmentAccess) {
	for _, warning := range format.AccessWarnings(as...) {
		fmt.Fprintf(w, "⚠ %s\n", warning)
	}
}

// accessModes completes --*-access values.
func accessModes(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return apitypes.ConfiguredAccessModes, cobra.ShellCompDirectiveNoFileComp
}
