package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/cli/internal/comment"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// commentMode says when CI commands upsert the preview comment (--comment).
type commentMode string

const (
	commentAuto   commentMode = "auto"   // on previews, when a forge token is available
	commentAlways commentMode = "always" // like auto, but warn when it can't be posted
	commentNever  commentMode = "never"
)

func (m *commentMode) String() string { return string(*m) }
func (m *commentMode) Type() string   { return "mode" }
func (m *commentMode) Set(s string) error {
	switch v := commentMode(strings.ToLower(s)); v {
	case commentAuto, commentAlways, commentNever:
		*m = v
	case "true":
		*m = commentAlways
	case "false":
		*m = commentNever
	default:
		return fmt.Errorf("must be auto, always or never")
	}
	return nil
}

// ciOpts are the options of CI commands.
type ciOpts struct {
	token    string // project token; default FORGE_PAGES_TOKEN, else the CI identity token
	audience string // OIDC audience to request; default the server's
	preview  int    // PR/MR number; default the pipeline's
	comment  commentMode
}

// commentFlags adds --comment[=auto|always|never] and its alias --no-comment.
func (o *ciOpts) commentFlags(cmd *cobra.Command) {
	o.comment = commentAuto
	f := cmd.Flags()
	f.Var(&o.comment, "comment", "upsert the preview comment: auto (on previews, when a forge token is available), always (and warn when it can't be posted) or never; --comment alone means always")
	f.Lookup("comment").NoOptDefVal = string(commentAlways)
	f.Var(noCommentFlag{&o.comment}, "no-comment", "don't post a preview comment (same as --comment=never)")
	f.Lookup("no-comment").NoOptDefVal = "true"
	cmd.MarkFlagsMutuallyExclusive("comment", "no-comment")
}

// noCommentFlag is --no-comment, a boolean alias of --comment=never.
type noCommentFlag struct{ m *commentMode }

func (f noCommentFlag) String() string   { return "false" }
func (f noCommentFlag) Type() string     { return "bool" }
func (f noCommentFlag) IsBoolFlag() bool { return true }
func (f noCommentFlag) Set(s string) error {
	switch s {
	case "true":
		*f.m = commentNever
	case "false":
	default:
		return fmt.Errorf("must be true or false")
	}
	return nil
}

type deployOpts struct {
	ciOpts
	delete     bool
	production bool
	config     string
}

func deployCmd(g *Globals) *cobra.Command {
	o := &deployOpts{}
	cmd := &cobra.Command{
		Use:   "deploy [dir]",
		Short: "Deploy a built site from CI (production on pushes, a preview on PRs)",
		Long: `Deploy a built site. The target is detected from the CI environment: production on a push to a
branch, a preview pr-<n> in a pull/merge request pipeline. The server enforces who may deploy where.

Credentials: the CI identity token of GitHub Actions, Forgejo/Gitea Actions (requested automatically)
or GitLab CI ($FORGE_PAGES_ID_TOKEN), or a project token (--token / $FORGE_PAGES_TOKEN).`,
		Example: `  forge-pages deploy ./dist
  forge-pages deploy --delete                         # on PR close
  FORGE_PAGES_TOKEN=fp_… forge-pages deploy dist --preview 42`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env := cienv.Detect(g.Getenv)
			if o.delete {
				return runDeletePreview(cmd.Context(), g, env, o.ciOpts)
			}
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			return runDeploy(cmd.Context(), g, env, o, dir)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&o.delete, "delete", false, "delete this PR's preview instead of deploying")
	f.BoolVar(&o.production, "production", false, "force a production deploy")
	f.IntVar(&o.preview, "preview", 0, "force a preview deploy for PR/MR `n`")
	f.StringVar(&o.config, "config", "", "repo config path (default ./forge-pages.yml)")
	f.StringVar(&o.token, "token", "", "project token (env FORGE_PAGES_TOKEN)")
	f.StringVar(&o.audience, "audience", "", "OIDC audience to request (default: the server's configured audience)")
	o.commentFlags(cmd)
	cmd.MarkFlagsMutuallyExclusive("production", "preview")
	return cmd
}

// ciClient is an API client for a CI command, authenticated with a project token (--token,
// FORGE_PAGES_TOKEN) or else the CI identity token for the audience (--audience, else the
// server's configured one).
func ciClient(ctx context.Context, g *Globals, env cienv.Env, o ciOpts) (*api.Client, error) {
	c, err := g.anonClient()
	if err != nil {
		return nil, err
	}
	token := o.token
	if token == "" {
		token = g.env("FORGE_PAGES_TOKEN")
	}
	if token != "" {
		return c.WithToken(strings.TrimSpace(token)), nil
	}
	audience := o.audience
	if audience == "" {
		if info, err := c.ServerInfo(ctx); err == nil && info.Audience != "" {
			audience = info.Audience
		} else {
			audience = c.Server()
		}
	}
	token, err = env.IDToken(ctx, audience)
	if err != nil {
		return nil, err
	}
	return c.WithToken(token), nil
}

// loadRepoConfig reads the repo config: path (--config) must exist; without it, ./forge-pages.yml
// is optional.
func loadRepoConfig(path string) (*repoconfig.Repo, error) {
	optional := path == ""
	if optional {
		path = repoconfig.FileName
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && optional {
		return &repoconfig.Repo{}, nil
	}
	if err != nil {
		return nil, err
	}
	return repoconfig.Parse(raw)
}

func runDeploy(ctx context.Context, g *Globals, env cienv.Env, o *deployOpts, dir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	repoCfg, err := loadRepoConfig(o.config)
	if err != nil {
		return err
	}
	c, err := ciClient(ctx, g, env, o.ciOpts)
	if err != nil {
		return err
	}

	meta := apitypes.DeployRequest{Target: apitypes.DeployTargetAuto, CommitSHA: env.SHA, Ref: env.Ref, Config: *repoCfg}
	switch {
	case o.production:
		meta.Target = apitypes.DeployTargetProduction
	case o.preview > 0:
		meta.Target, meta.Preview = apitypes.DeployTargetPreview, o.preview
	case env.PRNumber > 0:
		meta.Target, meta.Preview = apitypes.DeployTargetPreview, env.PRNumber
	}
	if meta.CommitSHA == "" {
		meta.CommitSHA = g.env("FORGE_PAGES_COMMIT_SHA")
	}

	res, err := c.Deploy(ctx, meta, func(w io.Writer) error { return WriteArchive(w, dir) }, g.deployProgress)
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		g.warnf("%s", w)
	}
	g.emitResult(res, res.URL, func(w io.Writer) { fmt.Fprintln(w, res.URL) })
	if res.Access != "" && res.Access != apitypes.AccessPublic && !g.Quiet && !g.JSON {
		fmt.Fprintf(g.Stderr, "Access: %s\n", cienv.AccessLabel(res.Access))
	}
	if err := env.WriteOutputs(cienv.Outputs{URL: res.URL, Project: res.Project, Environment: res.Environment, Access: res.Access, Warnings: res.Warnings}); err != nil {
		g.warnf("writing CI outputs: %v", err)
	}
	if pr := previewNumber(res); meta.Target == apitypes.DeployTargetPreview && pr > 0 && o.comment != commentNever {
		env.PRNumber = pr
		var notes []string
		if repoCfg.Name != "" || len(repoCfg.Domains) > 0 {
			notes = append(notes, "`name`/`domains` in forge-pages.yml only take effect on production deploys, after merging.")
		}
		postComment(ctx, g, env, comment.Info{
			URL: res.URL, Project: res.Project, Environment: res.Environment, Access: res.Access, SHA: meta.CommitSHA, Time: time.Now(), Notes: notes,
		}, o.comment)
	}
	return nil
}

// deployProgress prints a step of a deploy that waits. Repeated steps are printed too, so a CI job
// that waits doesn't look stuck. stdout stays reserved for the result.
func (g *Globals) deployProgress(p apitypes.DeployProgress) {
	if g.Quiet {
		return
	}
	msg := p.Message
	if msg == "" {
		msg = p.Stage
	}
	fmt.Fprintln(g.Stderr, msg)
}

// previewNumber is the PR/MR number of a preview deploy, 0 for production. Servers that don't
// send DeployResult.Preview yet name the environment "pr-<n>"; drop that fallback once every
// supported server sends it.
func previewNumber(res apitypes.DeployResult) int {
	if res.Preview > 0 {
		return res.Preview
	}
	n, _ := apitypes.ParsePreviewEnvironment(res.Environment)
	return n
}

func postComment(ctx context.Context, g *Globals, env cienv.Env, info comment.Info, mode commentMode) {
	err := comment.Upsert(ctx, env, comment.Body(info))
	switch {
	case err == nil:
	case errors.Is(err, comment.ErrNoToken) && mode != commentAlways:
		if env.Name == cienv.GitLab {
			return // the MR widget shows environment:url anyway
		}
		g.warnf("no forge token available, so no preview comment was posted (set FORGE_PAGES_FORGE_TOKEN or GITHUB_TOKEN)")
	default:
		g.warnf("preview comment not updated: %v", err)
	}
}

// runDeletePreview deletes this PR's preview from CI (deploy --delete, preview delete in CI).
func runDeletePreview(ctx context.Context, g *Globals, env cienv.Env, o ciOpts) error {
	n := o.preview
	if n == 0 {
		n = env.PRNumber
	}
	if n <= 0 {
		return apierr.New("invalid_preview", "no PR number: run this in a pull/merge request pipeline or pass --preview <n>")
	}
	if o.comment == "" {
		o.comment = commentAuto
	}
	c, err := ciClient(ctx, g, env, o)
	if err != nil {
		return err
	}
	res, err := c.DeletePreview(ctx, apitypes.CurrentRepoProject, int64(n))
	if err != nil {
		return err
	}
	environment := apitypes.PreviewEnvironment(n)
	g.emit(res, func(w io.Writer) {
		if res.Deleted {
			fmt.Fprintf(w, "Deleted preview %s of %s\n", environment, res.Project)
		} else {
			fmt.Fprintf(w, "No preview %s to delete\n", environment)
		}
	})
	_ = env.WriteOutputs(cienv.Outputs{Project: res.Project, Environment: environment, Deleted: true})
	if res.Deleted && o.comment != commentNever {
		env.PRNumber = n
		postComment(ctx, g, env, comment.Info{Project: res.Project, Environment: environment, Deleted: true}, o.comment)
	}
	return nil
}

// WriteArchive writes dir as a gzip-compressed tar. Symlinks to files are followed; symlinked
// directories and special files are skipped (the server rejects links).
func WriteArchive(w io.Writer, dir string) error {
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return tw.WriteHeader(&tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Now()})
		}
		info, err := os.Stat(p) // follows symlinks
		if err != nil {
			return nil // dangling symlink
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p) //nolint:gosec // G122: reading the user's own build output; symlinks are followed on purpose
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
