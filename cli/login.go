package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

func loginCmd(g *Globals) *cobra.Command {
	var forge, invite, mode string
	var noBrowser bool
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogin(cmd.Context(), cmd.InOrStdin(), g, forge, invite, mode, noBrowser, false)
		},
	}
	cmd.Flags().StringVar(&forge, "forge", "", "forge host to log in with (default: the only configured forge)")
	cmd.Flags().StringVar(&invite, "invite", "", "invite code (needed for your first login, unless the server is unclaimed)")
	cmd.Flags().StringVar(&mode, "mode", "", "force the login method: device or browser")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "don't try to open a browser")
	return cmd
}

func linkCmd(g *Globals) *cobra.Command {
	var forge, mode string
	var noBrowser bool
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogin(cmd.Context(), cmd.InOrStdin(), g, forge, "", mode, noBrowser, true)
		},
	}
	cmd.Flags().StringVar(&forge, "forge", "", "forge host of the identity (default: the only configured forge)")
	cmd.Flags().StringVar(&mode, "mode", "", "force the login method: device or browser")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "don't try to open a browser")
	return cmd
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
			var me meView
			if err := c.Do(cmd.Context(), http.MethodGet, "/api/v1/me", nil, &me); err != nil {
				return err
			}
			args, err = g.resolveArgs(cmd, args, argPick{
				Name: "identity",
				Hint: "List yours with: git pages whoami",
				Choices: func(*cobra.Command, []string) ([]Choice, error) {
					var out []Choice
					for _, i := range me.Identities {
						out = append(out, Choice{Value: i.Forge + "/" + i.Username, Label: "id " + i.UserID})
					}
					return out, nil
				},
			})
			if err != nil {
				return err
			}
			ident, err := me.identity(args[0])
			if err != nil {
				return err
			}
			if err := call(cmd.Context(), g, http.MethodDelete, fmt.Sprintf("/api/v1/me/identities/%d", ident.ID), nil, nil); err != nil {
				return err
			}
			g.printf("Unlinked %s/%s from %s.\n", ident.Forge, ident.Username, me.Account.Name)
			return nil
		},
	}
}

type loginStart struct {
	RequestID               string `json:"request_id"`
	Mode                    string `json:"mode"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	UserCode                string `json:"user_code"`
	BrowserURL              string `json:"browser_url"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
}

type loginDone struct {
	Status       string `json:"status"`
	SessionToken string `json:"session_token"`
	Linked       bool   `json:"linked"`
	Account      struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"account"`
}

// runLogin logs in, or with link, links an identity to the account that's logged in.
func runLogin(ctx context.Context, in io.Reader, g *Globals, forge, invite, mode string, noBrowser, link bool) error {
	c, err := g.client(link)
	if err != nil {
		return err
	}
	if invite != "" {
		c.Token = "" // redeeming an invite creates a new account; never link
	}
	if forge == "" && g.interactive() {
		if forge, err = pickForge(ctx, g, c); err != nil {
			return err
		}
	}
	body := map[string]string{"forge": forge, "invite": invite, "mode": mode}
	var start loginStart
	err = c.Do(ctx, http.MethodPost, "/api/v1/auth/device", body, &start)
	if e, ok := apierr.As(err); ok && e.Status == http.StatusUnauthorized && c.Token != "" && !link {
		c.Token = "" // stale session: start a fresh login
		err = c.Do(ctx, http.MethodPost, "/api/v1/auth/device", body, &start)
	}
	if err != nil {
		return err
	}
	switch start.Mode {
	case "device":
		fmt.Fprintf(g.Stderr, "Open %s and enter the code:\n\n    %s\n\n", start.VerificationURI, start.UserCode)
		if !noBrowser {
			u := start.VerificationURIComplete
			if u == "" {
				u = start.VerificationURI
			}
			openBrowser(ctx, u)
		}
	default:
		fmt.Fprintf(g.Stderr, "Opening your browser to log in. If it doesn't open, visit:\n\n    %s\n\n", start.BrowserURL)
		if !noBrowser {
			openBrowser(ctx, start.BrowserURL)
		}
	}
	fmt.Fprintln(g.Stderr, "Waiting for the login to complete…")
	interval := time.Duration(max(start.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(max(start.ExpiresIn, 60)) * time.Second)
	poll := &Client{Server: c.Server, HTTP: c.HTTP}
	pollBody := map[string]string{"request_id": start.RequestID}
	input := bufio.NewReader(in)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var res loginDone
		if err := poll.Do(ctx, http.MethodPost, "/api/v1/auth/poll", pollBody, &res); err != nil {
			return err
		}
		if res.Status == "confirmation_required" {
			fmt.Fprint(g.Stderr, "Paste the confirmation code shown in your browser: ")
			var code string
			if _, err := fmt.Fscan(input, &code); err != nil {
				return fmt.Errorf("reading browser confirmation code: %w", err)
			}
			pollBody["confirmation_code"] = code
			continue
		}
		if res.Status != "done" {
			continue
		}
		if res.Linked { // the session we sent stays in use
			if g.JSON {
				g.emitJSON(map[string]any{"server": c.Server, "account": res.Account, "linked": true})
				return nil
			}
			fmt.Fprintf(g.Stdout, "Linked the identity to %s on %s. See all of them with: git pages whoami\n", res.Account.Name, c.Server)
			return nil
		}
		if link {
			return fmt.Errorf("the server didn't link the identity; it may be too old for git pages link")
		}
		creds, _ := loadCredentials(g)
		creds.Servers[c.Server] = &ServerLogin{Token: res.SessionToken, Account: res.Account.Name}
		creds.Default = c.Server
		if err := saveCredentials(g, creds); err != nil {
			return fmt.Errorf("saving credentials: %w", err)
		}
		if g.JSON {
			g.emitJSON(map[string]any{"server": c.Server, "account": res.Account})
			return nil
		}
		fmt.Fprintf(g.Stdout, "Logged in to %s as %s (%s).\n", c.Server, res.Account.Name, res.Account.Role)
		return nil
	}
	return apierr.BadRequest("login_expired", "the login timed out").WithHint("Run git pages login again.")
}

// openBrowser opens u with the platform's URL handler. u comes from the server, as a single
// argument (no shell).
//
//nolint:gosec // G204: fixed programs, URL passed as one argument
func openBrowser(ctx context.Context, u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", u)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", u)
	}
	_ = cmd.Start()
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
			err = c.Do(cmd.Context(), http.MethodPost, "/api/v1/auth/logout", nil, nil)
			if e, ok := apierr.As(err); err != nil && (!ok || e.Status != http.StatusUnauthorized) {
				return err
			}
			creds, _ := loadCredentials(g)
			delete(creds.Servers, c.Server)
			if creds.Default == c.Server {
				creds.Default = ""
			}
			if err := saveCredentials(g, creds); err != nil {
				return err
			}
			g.printf("Logged out of %s.\n", c.Server)
			return nil
		},
	}
}

type meView struct {
	Account struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"account"`
	Identities []identityInfo `json:"identities"`
	Admins     *int           `json:"admins,omitempty"`
}

type identityInfo struct {
	ID       int64  `json:"id"`
	Forge    string `json:"forge"`
	Username string `json:"username"`
	UserID   string `json:"user_id"`
	LoggedIn bool   `json:"logged_in"`
}

// identity finds one of the account's identities by <forge>/<username> (case-insensitive).
func (me meView) identity(ref string) (identityInfo, error) {
	var names []string
	for _, i := range me.Identities {
		if strings.EqualFold(i.Forge+"/"+i.Username, ref) {
			return i, nil
		}
		names = append(names, i.Forge+"/"+i.Username)
	}
	return identityInfo{}, apierr.NotFound("identity_not_found", "you have no linked identity %q", ref).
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
			var me meView
			if err := c.Do(cmd.Context(), http.MethodGet, "/api/v1/me", nil, &me); err != nil {
				return err
			}
			if g.JSON {
				g.emitJSON(me)
				return nil
			}
			fmt.Fprintf(g.Stdout, "%s (account %d, %s) on %s\n", me.Account.Name, me.Account.ID, me.Account.Role, c.Server)
			for _, i := range me.Identities {
				note := ""
				if !i.LoggedIn {
					note = "  — no stored token; log in with it again to use it"
				}
				fmt.Fprintf(g.Stdout, "  %s/%s (id %s)%s\n", i.Forge, i.Username, i.UserID, note)
			}
			return nil
		},
	}
}

// pickForge asks which forge to log in with when more than one has login configured.
func pickForge(ctx context.Context, g *Globals, c *Client) (string, error) {
	var forges []struct {
		Host  string `json:"host"`
		Type  string `json:"type"`
		Login bool   `json:"login"`
	}
	if err := (&Client{Server: c.Server, HTTP: c.HTTP}).Do(ctx, http.MethodGet, "/api/v1/forges", nil, &forges); err != nil {
		return "", nil //nolint:nilerr // the forge list is optional (older servers): let the server pick
	}
	var choices []Choice
	for _, f := range forges {
		if f.Login {
			choices = append(choices, Choice{Value: f.Host, Label: f.Type})
		}
	}
	if len(choices) < 2 {
		return "", nil
	}
	return g.choose("Log in with", choices)
}
