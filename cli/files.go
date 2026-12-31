package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/download"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func deploymentFilesCmd(g *Globals) *cobra.Command {
	return listCmd(g, list[apitypes.DeploymentFile]{
		use: "files <project> <deployment-id> [<folder>]", short: "List a folder of a deployment (default: its root; repo writers)",
		picks: []argPick{projectArg(apitypes.Project.CanWrite), deploymentArg()}, optional: 1,
		fetch: func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[apitypes.DeploymentFile], error) {
			id, err := intArg(args[1], "deployment id")
			if err != nil {
				return api.List[apitypes.DeploymentFile]{}, err
			}
			folder := ""
			if len(args) > 2 {
				folder = args[2]
			}
			return c.DeploymentFiles(ctx, args[0], id, folder, opts)
		},
		header: "PATH\tSIZE",
		row: func(f apitypes.DeploymentFile) []string {
			name, size := format.DeploymentFile(f, f.Path)
			return []string{name, size}
		},
	})
}

// fileArg is a file of a deployment. It has no choices: a site can have thousands, in folders.
func fileArg() argPick {
	return argPick{Name: "file", Hint: "List files with: git pages deployment files <project> <deployment-id> [<folder>]"}
}

// savedFile is the JSON result of a download.
type savedFile struct {
	Path    string `json:"path"` // in the deployment
	SavedTo string `json:"saved_to"`
	Size    int64  `json:"size"`
}

func deploymentDownloadCmd(g *Globals) *cobra.Command {
	var to string
	var force bool
	cmd := &cobra.Command{
		Use: "download <project> <deployment-id> <file>", Short: "Download a file of a deployment (repo writers)",
		Long: `Download a file of a deployment. It is saved under its own name in the current folder.

The deployer chose the file's name and contents. Treat it like any file from the internet.`,
		Args: cobra.MaximumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, projectArg(apitypes.Project.CanWrite), deploymentArg(), fileArg())
			if err != nil {
				return err
			}
			id, err := intArg(args[1], "deployment id")
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			// Interrupting removes the partial file.
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			file := args[2]
			open := func() (io.ReadCloser, error) { return c.DeploymentFile(ctx, args[0], id, file) }
			if to == "-" {
				err = g.stream(open)
			} else {
				err = g.save(file, to, force, open)
			}
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return errAborted
			}
			return err
		},
	}
	cmd.Flags().StringVarP(&to, "output", "o", ".", "file or existing folder to save to; - writes to stdout")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing file")
	return cmd
}

// stream writes a file to stdout, and nothing else.
func (g *Globals) stream(open func() (io.ReadCloser, error)) error {
	src, err := open()
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(g.Stdout, src)
	return err
}

func (g *Globals) save(file, to string, force bool, open func() (io.ReadCloser, error)) error {
	dst, err := download.Target(file, to)
	if err != nil {
		return withHint(err, "unusable_name", "Choose one with --output <file>.")
	}
	size, err := download.Save(dst, force, open)
	if err != nil {
		return withHint(err, download.Exists, "Replace it with --force, or choose another file with --output <file>.")
	}
	g.emit(savedFile{Path: file, SavedTo: dst, Size: size}, func(w io.Writer) {
		fmt.Fprintf(w, "Saved %s (%s).\n", format.Printable(dst), format.Bytes(size))
	})
	return nil
}

// withHint adds a hint to an error with this code.
func withHint(err error, code, hint string) error {
	if e, ok := apierr.As(err); ok && e.Code == code {
		return e.WithHint("%s", hint)
	}
	return err
}
