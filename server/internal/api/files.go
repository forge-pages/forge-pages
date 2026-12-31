package api

import (
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"syscall"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/deploy"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/store"
)

// filesPermission is what browsing a deployment's files takes. Read isn't enough: everyone has it on a
// public repository, and the files may be behind an access policy or no longer served (ADR-0020).
const filesPermission = forge.Write

// GET /api/v1/projects/{p}/deployments/{id}/files?path=<folder>
func (a *API) listDeploymentFiles(r *request) (any, error) {
	f, err := a.openDeploymentFile(r)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !f.info.IsDir() {
		return nil, apierr.BadRequest("not_a_directory", "%q is a file, not a folder", f.name)
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, a.fileError(r, f.deployment, f.name, err)
	}
	out := make([]apitypes.DeploymentFile, 0, len(entries))
	for _, e := range entries {
		v := apitypes.DeploymentFile{Name: e.Name(), Path: path.Join(f.name, e.Name()), Type: wire.DeploymentFileTypeDirectory}
		if !e.IsDir() {
			info, err := e.Info()
			if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
				continue
			}
			if err != nil {
				return nil, err
			}
			size := info.Size()
			v.Type, v.Size = wire.DeploymentFileTypeFile, &size
		}
		out = append(out, v)
	}
	return page(r, out, fileRows)
}

// GET /api/v1/projects/{p}/deployments/{id}/files/content?path=<file>
//
// Site files are untrusted and this is the dashboard's origin. The headers keep a browser from ever
// rendering one here, whatever it contains.
func (a *API) getDeploymentFile(r *request) (any, error) {
	f, err := a.openDeploymentFile(r)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !f.info.Mode().IsRegular() {
		return nil, apierr.BadRequest("not_a_file", "%q is a folder, not a file", f.name)
	}
	h := r.w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(f.name)}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	r.written = true
	http.ServeContent(r.w, r.Request, "", time.Time{}, f)
	return nil, nil
}

// deploymentFile is an open file or folder of a deployment.
type deploymentFile struct {
	*os.File
	deployment int64
	name       string // "." for the root
	info       fs.FileInfo
}

// openDeploymentFile authorizes the request and opens its path. As when serving the site, os.Root
// confines it to the deployment's directory and links aren't followed.
func (a *API) openDeploymentFile(r *request) (deploymentFile, error) {
	f := deploymentFile{name: "."}
	_, d, _, err := a.projectDeployment(r, filesPermission)
	if err != nil {
		return f, err
	}
	f.deployment = d.ID
	given := r.URL.Query().Get("path")
	clean, err := deploy.CleanEntryName(given, 0)
	if err != nil {
		return f, apierr.BadRequest("invalid_path", "%q is not a path in a deployment", given)
	}
	if clean != "" {
		f.name = clean
	}
	root, err := os.OpenRoot(a.Deploy.Sites.Dir(d.ID))
	if err != nil {
		if a.deploymentGone(r, d.ID) {
			return f, deploymentNotFound()
		}
		return f, fmt.Errorf("opening deployment %d: %w", d.ID, err)
	}
	defer root.Close()
	if f.info, err = root.Lstat(f.name); err != nil {
		return f, a.fileError(r, d.ID, f.name, err)
	}
	if !f.info.IsDir() && !f.info.Mode().IsRegular() {
		return f, a.fileError(r, d.ID, f.name, fs.ErrNotExist)
	}
	if f.File, err = root.Open(f.name); err != nil {
		return f, a.fileError(r, d.ID, f.name, err)
	}
	return f, nil
}

// fileError is what the client learns when a path of a deployment can't be read.
func (a *API) fileError(r *request, deployment int64, name string, err error) error {
	switch {
	case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) && !errors.Is(err, syscall.ENAMETOOLONG):
		return fmt.Errorf("reading deployment %d: %w", deployment, err)
	case a.deploymentGone(r, deployment):
		return deploymentNotFound()
	default:
		return apierr.NotFound("file_not_found", "this deployment has no %q", name)
	}
}

// deploymentGone reports whether a deployment was removed since the request looked it up. Its row goes
// before its files.
func (a *API) deploymentGone(r *request, id int64) bool {
	_, err := a.Store.GetDeployment(r.ctx(), id)
	return store.IsNotFound(err)
}

var fileRows = collection[apitypes.DeploymentFile]{
	sort: []sortKey[apitypes.DeploymentFile]{
		{"name", func(f apitypes.DeploymentFile) string { return fileGroup(f) + f.Name }},
		{"size", func(f apitypes.DeploymentFile) string {
			if f.Size == nil {
				return ""
			}
			return sortNumber(*f.Size)
		}},
	},
	order:  "asc",
	search: func(f apitypes.DeploymentFile) []string { return []string{f.Name} },
	tie:    func(f apitypes.DeploymentFile) string { return f.Name },
}

// fileGroup puts folders before files.
func fileGroup(f apitypes.DeploymentFile) string {
	if f.Type == wire.DeploymentFileTypeDirectory {
		return "0"
	}
	return "1"
}
