package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/forge-pages/forge-pages/internal/config"
	"github.com/forge-pages/forge-pages/internal/server"
	"github.com/forge-pages/forge-pages/internal/version"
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
			fmt.Fprintf(g.Stdout, "forge-pages %s", v.Version)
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
				u = g.env("FORGE_PAGES_HEALTHCHECK_URL")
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
	cmd.Flags().StringVar(&u, "url", "", "health URL (env FORGE_PAGES_HEALTHCHECK_URL, default http://127.0.0.1:8080/healthz)")
	return cmd
}

func configPath(g *Globals, flag string) string {
	if flag != "" {
		return flag
	}
	if p := g.env("FORGE_PAGES_CONFIG"); p != "" {
		return p
	}
	if _, err := os.Stat(config.DefaultPath); err == nil {
		return config.DefaultPath
	}
	if _, err := os.Stat(config.LegacyDefaultPath); err == nil {
		return config.LegacyDefaultPath
	}
	return "" // env-only configuration
}

func serverCmd(g *Globals) *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the forge-pages server",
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
	cmd.PersistentFlags().StringVar(&cfgPath, "config", "", "server config file (env FORGE_PAGES_CONFIG, default "+config.DefaultPath+")")
	cmd.AddCommand(&cobra.Command{
		Use:   "backup <dir>",
		Short: "Write a consistent snapshot (database + deployments) into <dir>",
		Long:  "Write a consistent snapshot into <dir>: forge-pages.db (SQLite VACUUM INTO) and deployments/. Safe to run while the server is running.",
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
		Short: "Generate man pages (forge-pages.1 and one page per command)",
		RunE: func(_ *cobra.Command, args []string) error {
			if err := os.MkdirAll(args[0], 0o750); err != nil {
				return err
			}
			root.DisableAutoGenTag = true
			if err := doc.GenManTree(root, &doc.GenManHeader{Title: "FORGE-PAGES", Section: "1", Source: "forge-pages " + version.Get().Version, Manual: "forge-pages manual"}, args[0]); err != nil {
				return err
			}
			for _, name := range []string{"git-pages", "fp"} {
				if err := os.WriteFile(filepath.Join(args[0], name+".1"), []byte(".so man1/forge-pages.1\n"), 0o644); err != nil { //nolint:gosec // Installed man pages must be world-readable.
					return err
				}
			}
			return nil
		},
	}
}

// ---- doctor ----

func doctorCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the local installation, fp shadowing, the man page, the server and your login",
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
	d.checkExecutable("forge-pages", self, true)
	if _, err := exec.LookPath("git"); err != nil {
		d.warn("git is not installed; use `forge-pages <cmd>` directly")
	} else {
		d.checkExecutable("git-pages", self, true)
	}
	d.checkExecutable("fp", self, false)
	d.checkShellAlias(ctx)
	if out, err := exec.CommandContext(ctx, "man", "-w", "git-pages").Output(); err == nil {
		d.ok("man page: %s", strings.TrimSpace(string(out)))
	} else {
		d.warn("man page git-pages(1) not installed; use `git pages help` or `forge-pages --help`")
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
	d.ok("%s is reachable (forge-pages %s)", srv, info.Version)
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

func (d *doctor) checkExecutable(name, self string, required bool) {
	p, err := exec.LookPath(name)
	if err == nil && sameExecutable(self, p) {
		d.ok("%s on PATH: %s", name, p)
		return
	}
	message := fmt.Sprintf("%s resolves to %s, a different executable", name, p)
	if err != nil {
		message = name + " is not on PATH"
	}
	if required {
		d.fail("%s", message)
	} else {
		d.warn("%s. Run `forge-pages alias install` to install the short command", message)
	}
}

func (d *doctor) checkShellAlias(ctx context.Context) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, shell, "-ic", "alias fp 2>/dev/null").Output() //nolint:gosec // the user's own $SHELL
	if alias := strings.TrimSpace(string(out)); err == nil && alias != "" {
		d.warn("your shell defines an alias that shadows fp: %s. Run `unalias fp` after the alias is loaded", alias)
	}
}

// ---- alias install ----

func aliasCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "alias", Short: "Manage the fp and git-pages executable aliases"}
	var dir string
	var force bool
	install := &cobra.Command{
		Use: "install", Short: "Install fp and the git-pages subcommand next to forge-pages", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			self, err = filepath.EvalSymlinks(self)
			if err != nil {
				return err
			}
			if dir == "" {
				dir = filepath.Dir(self)
			}
			var errs []error
			for _, name := range []string{"git-pages", "fp"} {
				errs = append(errs, installAlias(g, name, dir, self, force))
			}
			return errors.Join(errs...)
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "directory for the symlink (default: next to forge-pages)")
	install.Flags().BoolVar(&force, "force", false, "replace conflicting aliases in the destination directory")
	cmd.AddCommand(install)
	return cmd
}

func installAlias(g *Globals, name, dir, self string, force bool) error {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	link := filepath.Join(dir, name)
	if sameExecutable(self, link) {
		g.printf("%s already runs forge-pages.\n", link)
		return nil
	}
	if existing, err := exec.LookPath(name); err == nil && !sameExecutable(self, existing) && !force {
		return fmt.Errorf("%s already resolves to %s; use --force to install beside forge-pages", name, existing)
	}
	if info, err := os.Lstat(link); err == nil {
		if !force || info.IsDir() {
			return fmt.Errorf("%s already exists", link)
		}
		if err := os.Remove(link); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	linkFile := os.Symlink
	if runtime.GOOS == "windows" {
		linkFile = os.Link
	}
	if err := linkFile(self, link); err != nil {
		return fmt.Errorf("creating %s: %w", link, err)
	}
	g.printf("Created %s → %s\n", link, self)
	return nil
}

func sameExecutable(a, b string) bool {
	info, err := os.Stat(a)
	if err != nil {
		return false
	}
	other, err := os.Stat(b)
	if err != nil || !other.Mode().IsRegular() || info.Size() != other.Size() {
		return false
	}
	if os.SameFile(info, other) {
		return true
	}
	// Standalone release archives contain equivalent binaries with distinct filenames.
	hashA, errA := executableHash(a)
	hashB, errB := executableHash(b)
	return errA == nil && errB == nil && hashA == hashB
}

func executableHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return string(hash.Sum(nil)), nil
}
