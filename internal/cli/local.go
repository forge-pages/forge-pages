package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/git-pages/git-pages/internal/config"
	"github.com/git-pages/git-pages/internal/server"
	"github.com/git-pages/git-pages/internal/version"
)

func versionCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "Print version information", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			v := version.Get()
			if g.JSON {
				g.emitJSON(v)
				return nil
			}
			fmt.Fprintf(g.Stdout, "git-pages %s", v.Version)
			if v.Commit != "" {
				fmt.Fprintf(g.Stdout, " (%s)", short(v.Commit))
			}
			if v.Devseed {
				fmt.Fprint(g.Stdout, " [devseed]")
			}
			fmt.Fprintln(g.Stdout)
			return nil
		},
	}
}

func healthcheckCmd(g *Globals) *cobra.Command {
	var u string
	cmd := &cobra.Command{
		Use: "healthcheck", Short: "Probe the local server's /healthz (for container HEALTHCHECKs)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if u == "" {
				u = g.env("GIT_PAGES_HEALTHCHECK_URL")
			}
			if u == "" {
				u = "http://127.0.0.1:8080/healthz"
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&u, "url", "", "health URL (env GIT_PAGES_HEALTHCHECK_URL, default http://127.0.0.1:8080/healthz)")
	return cmd
}

func configPath(g *Globals, flag string) string {
	if flag != "" {
		return flag
	}
	if p := g.env("GIT_PAGES_CONFIG"); p != "" {
		return p
	}
	if _, err := os.Stat(config.DefaultPath); err == nil {
		return config.DefaultPath
	}
	return "" // env-only configuration
}

func serverCmd(g *Globals) *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the git-pages server",
		Long:  "Run the server: the API, static site serving by Host header, and the internal /tls/ask listener.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(configPath(g, cfgPath))
			if err != nil {
				return err
			}
			log := server.NewLogger(cfg, g.Stderr)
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
	cmd.PersistentFlags().StringVar(&cfgPath, "config", "", "server config file (env GIT_PAGES_CONFIG, default "+config.DefaultPath+")")
	cmd.AddCommand(&cobra.Command{
		Use:   "backup <dir>",
		Short: "Write a consistent snapshot (database + deployments) into <dir>",
		Long:  "Write a consistent snapshot into <dir>: git-pages.db (SQLite VACUUM INTO) and deployments/. Safe to run while the server is running.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath(g, cfgPath))
			if err != nil {
				return err
			}
			if err := server.Backup(cmd.Context(), cfg, args[0]); err != nil {
				return err
			}
			g.printf("Backup written to %s\n", args[0])
			return nil
		},
	})
	return cmd
}

func manCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use: "__man <dir>", Hidden: true, Args: cobra.ExactArgs(1),
		Short: "Generate man pages (git-pages.1 and one page per command)",
		RunE: func(_ *cobra.Command, args []string) error {
			if err := os.MkdirAll(args[0], 0o750); err != nil {
				return err
			}
			root.DisableAutoGenTag = true
			return doc.GenManTree(root, &doc.GenManHeader{Title: "GIT-PAGES", Section: "1", Source: "git-pages " + version.Get().Version, Manual: "git-pages manual"}, args[0])
		},
	}
}

// ---- doctor ----

func doctorCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the local installation, gp shadowing, the man page, the server and your login",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := &doctor{g: g}
			d.run(cmd.Context())
			if d.failed {
				return fmt.Errorf("some checks failed")
			}
			return nil
		},
	}
}

type doctor struct {
	g      *Globals
	failed bool
}

func (d *doctor) ok(format string, a ...any) { fmt.Fprintf(d.g.Stdout, "  ok    "+format+"\n", a...) }

func (d *doctor) warn(format string, a ...any) { fmt.Fprintf(d.g.Stdout, "  warn  "+format+"\n", a...) }

func (d *doctor) fail(format string, a ...any) {
	d.failed = true
	fmt.Fprintf(d.g.Stdout, "  FAIL  "+format+"\n", a...)
}

func (d *doctor) run(ctx context.Context) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	fmt.Fprintln(d.g.Stdout, "Installation")
	if p, err := exec.LookPath("git-pages"); err != nil {
		d.fail("git-pages is not on PATH, so `git pages` won't work")
	} else {
		d.ok("git-pages on PATH: %s", p)
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.warn("git is not installed; use `git-pages <cmd>` directly")
	} else {
		d.ok("git found: `git pages <cmd>` works")
	}
	d.checkGP(self)
	if out, err := exec.CommandContext(ctx, "man", "-w", "git-pages").Output(); err == nil {
		d.ok("man page: %s", strings.TrimSpace(string(out)))
	} else {
		d.warn("man page git-pages(1) not installed: `git pages --help` won't work (use `git pages help`)")
	}

	fmt.Fprintln(d.g.Stdout, "Server")
	srv, err := d.g.serverURL()
	if err != nil {
		d.warn("no server configured (pass --server or log in)")
		return
	}
	c := &Client{Server: srv, HTTP: &http.Client{Timeout: 10 * time.Second}}
	var info struct {
		Version   string `json:"version"`
		Unclaimed bool   `json:"unclaimed"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/server", nil, &info); err != nil {
		d.fail("%s is not reachable: %v", srv, err)
		return
	}
	d.ok("%s is reachable (git-pages %s)", srv, info.Version)
	if info.Unclaimed {
		d.warn("the server is unclaimed: the next login becomes admin. Run `git pages login --server %s` now", srv)
	}
	fmt.Fprintln(d.g.Stdout, "Login")
	cl, err := d.g.client(true)
	if err != nil {
		d.warn("not logged in to %s", srv)
		return
	}
	var me meView
	if err := cl.Do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		d.fail("session rejected: %v (run `git pages login`)", err)
		return
	}
	d.ok("logged in as %s (%s)", me.Account.Name, me.Account.Role)
	for _, i := range me.Identities {
		if !i.LoggedIn {
			d.warn("no stored token for %s/%s: run `git pages login --forge %s`", i.Forge, i.Username, i.Forge)
		}
	}
	if me.Admins != nil && *me.Admins == 1 {
		d.warn("you are the only admin. If you lose access to your forge account there is no recovery; promote a second admin (`git pages user promote <id>`)")
	}
}

// checkGP reports whether `gp` resolves to this binary, and whether a shell alias shadows it.
func (d *doctor) checkGP(self string) {
	p, err := exec.LookPath("gp")
	switch {
	case err != nil:
		d.ok("gp is not installed (optional; `git pages alias install` creates it)")
	default:
		target, _ := filepath.EvalSymlinks(p)
		if target == self {
			d.ok("gp → %s", p)
		} else {
			d.warn("gp on PATH is %s, which is not git-pages", p)
		}
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, shell, "-ic", "alias gp 2>/dev/null").Output() //nolint:gosec // the user's own $SHELL
	if alias := strings.TrimSpace(string(out)); err == nil && alias != "" {
		d.warn("your shell defines an alias that shadows gp: %s (e.g. oh-my-zsh's git plugin). Run `unalias gp` in your shell rc after the plugin loads, or use another alias", alias)
	}
}

// ---- alias install ----

func aliasCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "alias", Short: "Manage the optional gp short name"}
	var dir string
	var force bool
	install := &cobra.Command{
		Use: "install", Short: "Create the gp symlink next to git-pages (with conflict checks)", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			self, _ = filepath.EvalSymlinks(self)
			if dir == "" {
				dir = filepath.Dir(self)
			}
			link := filepath.Join(dir, "gp")
			if existing, err := exec.LookPath("gp"); err == nil && !force {
				if t, _ := filepath.EvalSymlinks(existing); t != self {
					return fmt.Errorf("`gp` already resolves to %s (not git-pages); not creating the symlink. Use --force to override, or alias it yourself", existing)
				}
			}
			if _, err := os.Lstat(link); err == nil {
				if t, _ := filepath.EvalSymlinks(link); t == self {
					g.printf("%s already points at git-pages.\n", link)
					return nil
				}
				if !force {
					return fmt.Errorf("%s already exists; use --force to replace it", link)
				}
				if err := os.Remove(link); err != nil {
					return err
				}
			}
			if err := os.Symlink(self, link); err != nil {
				return fmt.Errorf("creating %s: %w (try --dir with a writable directory on PATH)", link, err)
			}
			g.printf("Created %s → %s\n", link, self)
			return nil
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "directory for the symlink (default: next to git-pages)")
	install.Flags().BoolVar(&force, "force", false, "replace an existing gp")
	cmd.AddCommand(install)
	return cmd
}
