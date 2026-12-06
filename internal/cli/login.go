package cli

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/internal/apierr"
)

func loginCmd(g *Globals) *cobra.Command {
	var forge, invite, mode string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in with a forge account (the first login on a new server becomes admin)",
		Long: `Log in to a forge-pages server with your forge account.

Uses the OAuth device flow where the forge supports it (GitHub, GitLab ≥ 17.1), and a browser login
otherwise. While logged in, "login --forge <host>" links another forge identity to your account.`,
		Example: `  git pages login --server https://pages.example.com
  git pages login --server https://pages.example.com --invite fpi_…
  git pages login --forge codeberg.org`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogin(cmd.Context(), g, forge, invite, mode, noBrowser)
		},
	}
	cmd.Flags().StringVar(&forge, "forge", "", "forge host to log in with (default: the only configured forge)")
	cmd.Flags().StringVar(&invite, "invite", "", "invite code (needed for your first login, unless the server is unclaimed)")
	cmd.Flags().StringVar(&mode, "mode", "", "force the login method: device or browser")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "don't try to open a browser")
	return cmd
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
	Account      struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"account"`
}

func runLogin(ctx context.Context, g *Globals, forge, invite, mode string, noBrowser bool) error {
	c, err := g.client(false)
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
	if e, ok := apierr.As(err); ok && e.Status == http.StatusUnauthorized && c.Token != "" {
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
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var res loginDone
		if err := poll.Do(ctx, http.MethodPost, "/api/v1/auth/poll", map[string]string{"request_id": start.RequestID}, &res); err != nil {
			return err
		}
		if res.Status != "done" {
			continue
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
	Identities []struct {
		Forge    string `json:"forge"`
		Username string `json:"username"`
		UserID   string `json:"user_id"`
		LoggedIn bool   `json:"logged_in"`
	} `json:"identities"`
	Admins *int `json:"admins,omitempty"`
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
				fmt.Fprintf(g.Stdout, "  %s/%s (id %s)\n", i.Forge, i.Username, i.UserID)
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
