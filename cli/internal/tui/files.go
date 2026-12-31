package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/download"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// filesScreen lists one folder of a deployment; folder "" is its root.
func (m *model) filesScreen(name string, deployment int64, folder string) *screen {
	return &screen{
		title:   "Files",
		columns: []col{{title: "NAME", width: 20, flex: true}, {title: "SIZE", width: 9}},
		empty:   "This folder is empty.",
		load: func(ctx context.Context, opts api.ListOptions) (rowPage, error) {
			fs, err := m.api().DeploymentFiles(ctx, name, deployment, folder, opts)
			rows := make([]row, 0, len(fs.Items))
			for _, f := range fs.Items {
				shown, size := format.DeploymentFile(f, f.Name)
				rows = append(rows, row{key: f.Path, data: f, cells: []string{shown, size}})
			}
			return pageOf(fs, rows), err
		},
		enter: func(r row) *group {
			f, _ := payload[apitypes.DeploymentFile](r)
			if f.Type != wire.DeploymentFileTypeDirectory {
				return nil
			}
			return newGroup(format.Printable(f.Name), m.filesScreen(name, deployment, f.Path))
		},
		actions: []action{{
			key: "d", help: "download", needRow: true,
			run: func(_ context.Context, r row, _ string) (result, error) {
				f, _ := payload[apitypes.DeploymentFile](r)
				if f.Type != wire.DeploymentFileTypeFile {
					return result{}, fmt.Errorf("only files can be downloaded: open the folder with enter")
				}
				return m.download(name, deployment, f, false)
			},
		}},
	}
}

// download saves a file under its own name in the folder the TUI was started in.
func (m *model) download(name string, deployment int64, f apitypes.DeploymentFile, overwrite bool) (result, error) {
	folder, err := os.Getwd()
	if err != nil {
		return result{}, err
	}
	// Only the last part of the server's path counts, whatever it says the name is.
	dst, err := download.Target(f.Path, folder)
	if err != nil {
		return result{}, err
	}
	shown := format.Printable(path.Base(f.Path))
	_, size := format.DeploymentFile(f, "")
	return result{wait: &wait{
		title: "Download", text: fmt.Sprintf("Saving %s (%s) to %s", shown, size, format.Printable(folder)),
		run: func(ctx context.Context) (result, error) {
			m.downloads.Add(1)
			defer m.downloads.Done()
			_, err := download.Save(dst, overwrite, func() (io.ReadCloser, error) {
				return m.api().DeploymentFile(ctx, name, deployment, f.Path)
			})
			if e, ok := apierr.As(err); ok && e.Code == download.Exists && !overwrite {
				return result{prompt: &action{
					confirm: func(row, string) string {
						return fmt.Sprintf("%s already exists in %s. Replace it?", shown, format.Printable(folder))
					},
					run: func(context.Context, row, string) (result, error) { return m.download(name, deployment, f, true) },
				}}, nil
			}
			if err != nil {
				return result{}, err
			}
			return result{status: "Saved " + shown + " to " + format.Printable(folder)}, nil
		},
	}}, nil
}
