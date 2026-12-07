package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/cli/internal/comment"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

type deployOpts struct {
	delete     bool
	production bool
	preview    int
	config     string
	comment    bool
	noComment  bool
	token      string
	audience   string
}

func deployCmd(g *Globals) *cobra.Command {
	o := &deployOpts{}
	cmd := &cobra.Command{
		Use:   "deploy [dir]",
		Short: "Deploy a built site from CI (production on pushes, a preview on PRs)",
		Long: `Deploy a built site. The target is detected from the CI environment: production on a push to a
branch, a preview pr-<n> in a pull/merge request pipeline. The server enforces who may deploy where.

Credentials: the CI identity token of GitHub Actions, Forgejo/Gitea Actions (requested automatically)
or GitLab CI ($FORGE_PAGES_ID_TOKEN), or a deploy token (--token / $FORGE_PAGES_TOKEN).`,
		Example: `  forge-pages deploy ./dist
  forge-pages deploy --delete                         # on PR close
  FORGE_PAGES_TOKEN=fp_… forge-pages deploy dist --preview 42`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			return runDeploy(cmd.Context(), g, o, dir)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&o.delete, "delete", false, "delete this PR's preview instead of deploying")
	f.BoolVar(&o.production, "production", false, "force a production deploy")
	f.IntVar(&o.preview, "preview", 0, "force a preview deploy for PR/MR `n`")
	f.StringVar(&o.config, "config", "", "repo config path (default ./forge-pages.yml)")
	f.BoolVar(&o.comment, "comment", false, "upsert the preview comment (default: on for previews when a forge token is available)")
	f.BoolVar(&o.noComment, "no-comment", false, "don't post a preview comment")
	f.StringVar(&o.token, "token", "", "deploy token (env FORGE_PAGES_TOKEN)")
	f.StringVar(&o.audience, "audience", "", "OIDC audience to request (default: the server's configured audience)")
	cmd.MarkFlagsMutuallyExclusive("production", "preview")
	cmd.MarkFlagsMutuallyExclusive("comment", "no-comment")
	return cmd
}

// credential returns the bearer token for a CI command.
func ciCredential(ctx context.Context, g *Globals, c *Client, env cienv.Env, token, audience string) (string, error) {
	if token == "" {
		token = g.env("FORGE_PAGES_TOKEN")
	}
	if token != "" {
		return strings.TrimSpace(token), nil
	}
	if audience == "" {
		var info struct {
			Audience string `json:"audience"`
		}
		if err := c.Do(ctx, http.MethodGet, "/api/v1/server", nil, &info); err == nil && info.Audience != "" {
			audience = info.Audience
		} else {
			audience = c.Server
		}
	}
	return env.IDToken(ctx, audience, nil)
}

func runDeploy(ctx context.Context, g *Globals, o *deployOpts, dir string) error {
	env := cienv.Detect(g.Getenv)
	srv, err := g.serverURL()
	if err != nil {
		return err
	}
	c := &Client{Server: srv, HTTP: &http.Client{Timeout: 0}}
	if o.delete {
		return runDeletePreview(ctx, g, c, env, o)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	cfgPath, mustExist := o.config, true
	if cfgPath == "" {
		cfgPath, mustExist = repoconfig.FileName, false
	}
	repoCfg, err := repoconfig.Load(cfgPath, mustExist)
	if err != nil {
		return err
	}
	cred, err := ciCredential(ctx, g, c, env, o.token, o.audience)
	if err != nil {
		return err
	}
	c.Token = cred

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

	res, err := upload(ctx, c, meta, dir)
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		g.warnf("%s", w)
	}
	if g.JSON {
		g.emitJSON(res)
	} else {
		fmt.Fprintln(g.Stdout, res.URL)
	}
	if err := env.WriteOutputs(cienv.Outputs{URL: res.URL, Project: res.Project, Environment: res.Environment, Warnings: res.Warnings}); err != nil {
		g.warnf("writing CI outputs: %v", err)
	}
	if meta.Target == apitypes.DeployTargetPreview && strings.HasPrefix(res.Environment, "pr-") && wantComment(o) {
		pr, _ := strconv.Atoi(strings.TrimPrefix(res.Environment, "pr-"))
		env.PRNumber = pr
		var notes []string
		if repoCfg.Name != "" || repoCfg.Domain != "" {
			notes = append(notes, "`name`/`domain` in forge-pages.yml only take effect on production deploys, after merging.")
		}
		postComment(ctx, g, env, comment.Info{
			URL: res.URL, Project: res.Project, Environment: res.Environment, SHA: meta.CommitSHA, Time: time.Now(), Notes: notes,
		}, o.comment)
	}
	return nil
}

func wantComment(o *deployOpts) bool { return !o.noComment }

func postComment(ctx context.Context, g *Globals, env cienv.Env, info comment.Info, explicit bool) {
	err := comment.Upsert(ctx, env, nil, comment.Body(info))
	switch {
	case err == nil:
	case errors.Is(err, comment.ErrNoToken) && !explicit:
		if env.Name == cienv.GitLab {
			return // the MR widget shows environment:url anyway
		}
		g.warnf("no forge token available, so no preview comment was posted (set FORGE_PAGES_FORGE_TOKEN or GITHUB_TOKEN)")
	default:
		g.warnf("preview comment not updated: %v", err)
	}
}

func runDeletePreview(ctx context.Context, g *Globals, c *Client, env cienv.Env, o *deployOpts) error {
	n := o.preview
	if n == 0 {
		n = env.PRNumber
	}
	if n <= 0 {
		return apierr.BadRequest("invalid_preview", "no PR number: run this in a pull/merge request pipeline or pass --preview <n>")
	}
	cred, err := ciCredential(ctx, g, c, env, o.token, o.audience)
	if err != nil {
		return err
	}
	c.Token = cred
	var res struct {
		Deleted     bool   `json:"deleted"`
		Project     string `json:"project"`
		Environment string `json:"environment"`
	}
	if err := c.Do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/projects/_/previews/%d", n), nil, &res); err != nil {
		return err
	}
	switch {
	case g.JSON:
		g.emitJSON(res)
	case res.Deleted:
		g.printf("Deleted preview pr-%d of %s\n", n, res.Project)
	default:
		g.printf("No preview pr-%d to delete\n", n)
	}
	_ = env.WriteOutputs(cienv.Outputs{Project: res.Project, Environment: fmt.Sprintf("pr-%d", n), Deleted: true})
	if res.Deleted && wantComment(o) {
		env.PRNumber = n
		postComment(ctx, g, env, comment.Info{Project: res.Project, Environment: fmt.Sprintf("pr-%d", n), Deleted: true}, o.comment)
	}
	return nil
}

// upload streams a multipart body (meta JSON, then the tar.gz of dir) to POST /api/v1/deployments.
func upload(ctx context.Context, c *Client, meta apitypes.DeployRequest, dir string) (*apitypes.DeployResult, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			mh := textproto.MIMEHeader{}
			mh.Set("Content-Disposition", `form-data; name="meta"`)
			mh.Set("Content-Type", "application/json")
			w, err := mw.CreatePart(mh)
			if err != nil {
				return err
			}
			if err := json.NewEncoder(w).Encode(meta); err != nil {
				return err
			}
			ah := textproto.MIMEHeader{}
			ah.Set("Content-Disposition", `form-data; name="archive"; filename="site.tar.gz"`)
			ah.Set("Content-Type", "application/gzip")
			if w, err = mw.CreatePart(ah); err != nil {
				return err
			}
			if err := WriteArchive(w, dir); err != nil {
				return err
			}
			return mw.Close()
		}()
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/v1/deployments"), pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var res apitypes.DeployResult
	if err := c.send(req, &res); err != nil {
		return nil, err
	}
	return &res, nil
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
