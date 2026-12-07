package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/version"
)

func versionCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "Print version information", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			v := version.Get()
			g.emitResult(v, versionLine(v), func(w io.Writer) { fmt.Fprintln(w, versionLine(v)) })
			return nil
		},
	}
}

// versionLine is the human version output, shared by `version` and `--version`.
func versionLine(v version.Info) string {
	s := "forge-pages " + v.Version
	if v.Commit != "" {
		s += " (" + format.ShortSHA(v.Commit) + ")"
	}
	if v.Devseed {
		s += " [devseed]"
	}
	return s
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

// doctorTimeout bounds each API call of doctor: an unreachable server should fail fast.
const doctorTimeout = 10 * time.Second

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
	c, err := d.g.client(false)
	if err != nil {
		d.fail("%v", err)
		return
	}
	c = c.WithTimeout(doctorTimeout)
	info, err := c.Anonymous().ServerInfo(ctx)
	if err != nil {
		d.fail("%s is not reachable: %v", srv, err)
		return
	}
	d.ok("%s is reachable (forge-pages %s)", srv, info.Version)
	if info.Unclaimed {
		d.warn("the server is unclaimed: the next login becomes admin. Run `git pages login --server %s` now", srv)
	}
	fmt.Fprintln(d.g.Stdout, "Login")
	if !c.HasToken() {
		d.warn("not logged in to %s", srv)
		return
	}
	me, err := c.Me(ctx)
	if err != nil {
		d.fail("session rejected: %v (run `git pages login`)", err)
		return
	}
	d.ok("logged in as %s (%s)", me.Account.Name, me.Account.Role)
	for _, i := range me.Identities {
		if !i.LoggedIn {
			d.warn("no stored token for %s: run `git pages login --forge %s`", i.Ref(), i.Forge)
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
	shell := d.g.env("SHELL")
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
