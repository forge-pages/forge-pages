package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/credentials"
	"github.com/forge-pages/forge-pages/cli/internal/login"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// loginOpts are the flags of `login` and `link`.
type loginOpts struct {
	forge     string
	invite    string
	mode      string
	noBrowser bool
	link      bool // link an identity to the account that's logged in, instead of logging in
}

func (o *loginOpts) flags(cmd *cobra.Command, forgeHelp string) {
	cmd.Flags().StringVar(&o.forge, "forge", "", forgeHelp)
	cmd.Flags().StringVar(&o.mode, "mode", "", "force the login method: device or browser")
	cmd.Flags().BoolVar(&o.noBrowser, "no-browser", false, "don't try to open a browser")
}

func loginCmd(g *Globals) *cobra.Command {
	o := &loginOpts{}
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in with a forge account (the first login on a new server becomes admin)",
		Long: `Log in to a forge-pages server with your forge account.

Uses the OAuth device flow where the forge supports it (GitHub, GitLab ≥ 17.1), and a browser login
otherwise. While logged in, logging in again links the forge identity to your account (see "link").`,
		Example: `  git pages login --server https://pages.example.com
  git pages login --server https://pages.example.com --invite fpi_…
  git pages login --forge codeberg.org`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runLogin(cmd.Context(), g, *o) },
	}
	o.flags(cmd, "forge host to log in with (default: the only configured forge)")
	cmd.Flags().StringVar(&o.invite, "invite", "", "invite code (needed for your first login, unless the server is unclaimed)")
	return cmd
}

func linkCmd(g *Globals) *cobra.Command {
	o := &loginOpts{link: true}
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Link another forge identity to your account",
		Long: `Link another forge identity to the account you're logged in with. You can then log in with
either, and your account may do what any of its identities may do on the forge.

You can link several users of the same forge (e.g. a personal and a work GitHub user): sign in to
the forge as the other user when the browser opens, or use a private window.`,
		Example: `  git pages link --forge codeberg.org
  git pages link --forge github.com --no-browser`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runLogin(cmd.Context(), g, *o) },
	}
	o.flags(cmd, "forge host of the identity (default: the only configured forge)")
	return cmd
}

// loginResult is the JSON result of `login` and `link`. Fields are in JSON key order.
type loginResult struct {
	Account apitypes.Account `json:"account"`
	Linked  bool             `json:"linked,omitempty"`
	Server  string           `json:"server"`
}

// runLogin logs in, or with o.link, links an identity to the account that's logged in: start the
// login, show how to continue it, wait for it, then store the session.
func runLogin(ctx context.Context, g *Globals, o loginOpts) error {
	c, err := g.client(o.link) // logged in already, a login links the identity too
	if err != nil {
		return err
	}
	if o.invite != "" {
		c = c.Anonymous() // redeeming an invite creates a new account; never link
	}
	if o.forge == "" && g.interactive() {
		if o.forge, err = pickForge(ctx, g, c); err != nil {
			return err
		}
	}
	s, err := login.Begin(ctx, c, apitypes.LoginStartRequest{Forge: o.forge, Invite: o.invite, Mode: o.mode}, login.Options{Link: o.link})
	if err != nil {
		return err
	}
	if s.IsDevice() {
		fmt.Fprintf(g.Stderr, "Open %s and enter the code:\n\n    %s\n\n", s.Start.VerificationURI, s.Start.UserCode)
	} else {
		fmt.Fprintf(g.Stderr, "Opening your browser to log in. If it doesn't open, visit:\n\n    %s\n\n", s.Start.BrowserURL)
	}
	if !o.noBrowser {
		_ = openBrowser(ctx, s.URL()) // the URL is printed above
	}
	fmt.Fprintln(g.Stderr, "Waiting for the login to complete…")
	res, err := s.Wait(ctx, func(context.Context) (string, error) {
		return g.prompts().line("Paste the confirmation code shown in your browser: ")
	})
	if errors.Is(err, login.ErrExpired) {
		return apierr.New("login_expired", "the login timed out").WithHint("Run git pages login again.")
	}
	if err != nil {
		return err
	}
	out := loginResult{Account: *res.Account, Linked: res.Linked, Server: c.Server()}
	if res.Linked { // the session we sent stays in use
		g.emit(out, func(w io.Writer) {
			fmt.Fprintf(w, "Linked the identity to %s on %s. See all of them with: git pages whoami\n", out.Account.Name, out.Server)
		})
		return nil
	}
	if o.link {
		return errors.New("the server didn't link the identity; it may be too old for git pages link")
	}
	creds := g.credentials().file
	creds.Servers[out.Server] = &credentials.Login{Token: res.SessionToken, Account: out.Account.Name}
	creds.Default = out.Server
	if err := g.saveCredentials(); err != nil {
		return fmt.Errorf("saving credentials: %w", err)
	}
	g.emit(out, func(w io.Writer) {
		fmt.Fprintf(w, "Logged in to %s as %s (%s).\n", out.Server, out.Account.Name, out.Account.Role)
	})
	return nil
}

// pickForge asks which forge to log in with when more than one has login configured.
func pickForge(ctx context.Context, g *Globals, c *api.Client) (string, error) {
	forges, err := c.Anonymous().LoginForges(ctx)
	if err != nil || len(forges) < 2 {
		return "", nil //nolint:nilerr // the forge list is optional (older servers): let the server pick
	}
	choices := make([]Choice, len(forges))
	for i, f := range forges {
		choices[i] = Choice{Value: f.Host, Label: f.Type}
	}
	return g.choose("Log in with", choices)
}

// openBrowser opens u with the platform's URL handler. u comes from the server, as a single
// argument (no shell). The browser outlives ctx.
//
//nolint:gosec // G204: fixed programs, URL passed as one argument
func openBrowser(ctx context.Context, u string) error {
	if err := checkWebURL(u); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", u)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", u)
	}
	return startBrowser(cmd, browserGrace)
}

// checkWebURL refuses what a URL handler would open as a file or with another program.
func checkWebURL(u string) error {
	p, err := url.Parse(u)
	if err != nil {
		return fmt.Errorf("not a web address: %w", err)
	}
	if p.Scheme != "http" && p.Scheme != "https" || p.Hostname() == "" {
		return fmt.Errorf("not a web address: %q", u)
	}
	return nil
}

// browserGrace is how long a URL handler may take to fail. xdg-open exits with an error when it finds no
// browser, but some handlers run until the browser is closed.
const browserGrace = 2 * time.Second

// startBrowser runs a URL handler and reports a failure within grace. One that still runs then counts as
// opened, and is reaped when it exits.
func startBrowser(cmd *exec.Cmd, grace time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			return fmt.Errorf("%s failed: %w", filepath.Base(cmd.Path), err)
		}
	case <-time.After(grace):
	}
	return nil
}

func logoutCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke your session and forget the stored credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := g.client(true)
			if err != nil {
				return err
			}
			err = c.Logout(cmd.Context())
			if e, ok := apierr.As(err); err != nil && (!ok || e.Status != http.StatusUnauthorized) {
				return err
			}
			creds := g.credentials().file
			delete(creds.Servers, c.Server())
			if creds.Default == c.Server() {
				creds.Default = ""
			}
			if err := g.saveCredentials(); err != nil {
				return err
			}
			g.emit(noContent, func(w io.Writer) { fmt.Fprintf(w, "Logged out of %s.\n", c.Server()) })
			return nil
		},
	}
}

func unlinkCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "unlink <forge>/<username>",
		Short: "Unlink one of your forge identities",
		Long: `Unlink one of your account's forge identities: you can no longer log in with it, and it no
longer counts for your permissions. Your last identity can't be unlinked.`,
		Example: `  git pages unlink github.com/alice-work`,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client(true)
			if err != nil {
				return err
			}
			me, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			args, err = g.resolveArgs(cmd, args, identityArg(me))
			if err != nil {
				return err
			}
			ident, err := findIdentity(me, args[0])
			if err != nil {
				return err
			}
			res, err := c.UnlinkIdentity(cmd.Context(), ident.ID)
			if err != nil {
				return err
			}
			g.emit(res, func(w io.Writer) { fmt.Fprintf(w, "Unlinked %s from %s.\n", ident.Ref(), me.Account.Name) })
			return nil
		},
	}
}

// findIdentity finds one of the account's identities by <forge>/<username> (case-insensitive).
func findIdentity(me apitypes.Me, ref string) (apitypes.Identity, error) {
	var names []string
	for _, i := range me.Identities {
		if strings.EqualFold(i.Ref(), ref) {
			return i, nil
		}
		names = append(names, i.Ref())
	}
	return apitypes.Identity{}, apierr.New("identity_not_found", "you have no linked identity %q", ref).
		WithHint("Yours: %s", strings.Join(names, ", "))
}

func whoamiCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show your account and linked forge identities",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := g.client(true)
			if err != nil {
				return err
			}
			me, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			g.emit(me, func(w io.Writer) {
				fmt.Fprintf(w, "%s (account %d, %s) on %s\n", me.Account.Name, me.Account.ID, me.Account.Role, c.Server())
				for _, i := range me.Identities {
					note := ""
					if !i.LoggedIn {
						note = "  — no stored token; log in with it again to use it"
					}
					fmt.Fprintf(w, "  %s (id %s)%s\n", i.Ref(), i.UserID, note)
				}
			})
			return nil
		},
	}
}
