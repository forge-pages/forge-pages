// Package serve routes requests by Host and serves deployed sites (spec 4.1, 4.5).
package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// HostKind classifies a request host.
type HostKind int

const (
	HostOther      HostKind = iota // not under the base domain
	HostBase                       // the base domain itself
	HostProduction                 // <name>.<base>
	HostPreview                    // pr-<n>.<name>.<base>
	HostInvalid                    // under the base domain but not a valid site host
)

var prLabel = regexp.MustCompile(`^pr-([1-9][0-9]{0,9})$`)

// NormalizeHost lowercases and strips the port and a trailing dot.
func NormalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(h, ".")
}

// ParseHost classifies a normalised host relative to the base domain.
func ParseHost(host, base string) (kind HostKind, name string, pr int) {
	if host == base {
		return HostBase, "", 0
	}
	sub, ok := strings.CutSuffix(host, "."+base)
	if !ok || sub == "" {
		return HostOther, "", 0
	}
	labels := strings.Split(sub, ".")
	switch len(labels) {
	case 1:
		if repoconfig.ValidLabel(labels[0]) {
			return HostProduction, labels[0], 0
		}
	case 2:
		if m := prLabel.FindStringSubmatch(labels[0]); m != nil && repoconfig.ValidLabel(labels[1]) {
			n, _ := strconv.Atoi(m[1])
			return HostPreview, labels[1], n
		}
	}
	return HostInvalid, "", 0
}

// Site is a resolved environment to serve.
type Site struct {
	ProjectName  string
	DeploymentID int64
	Preview      bool
	Config       *Compiled
}

// Compiled is a parsed repo config with compiled patterns.
type Compiled struct {
	Repo      *repoconfig.Repo
	redirects []compiledRedirect
	headers   []compiledHeader
}

type compiledRedirect struct {
	pattern repoconfig.Pattern
	to      string
	status  int
}

type compiledHeader struct {
	pattern repoconfig.Pattern
	set     map[string]string
}

// Compile parses the stored JSON config of a deployment.
func Compile(raw string) (*Compiled, error) {
	var r repoconfig.Repo
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
	}
	c := &Compiled{Repo: &r}
	for _, rd := range r.Redirects {
		p, err := repoconfig.ParsePattern(rd.From)
		if err != nil {
			return nil, err
		}
		status := rd.Status
		if status == 0 {
			status = http.StatusMovedPermanently
		}
		c.redirects = append(c.redirects, compiledRedirect{p, rd.To, status})
	}
	for _, h := range r.Headers {
		p, err := repoconfig.ParsePattern(h.For)
		if err != nil {
			return nil, err
		}
		c.headers = append(c.headers, compiledHeader{p, h.Set})
	}
	return c, nil
}

// Handler serves sites and hands everything else to API.
type Handler struct {
	Store      *store.Store
	DataDir    string
	BaseDomain string
	// APIHosts are hosts (besides the base domain) that serve the API, e.g. public_url's host.
	APIHosts map[string]bool
	API      http.Handler
	Log      *slog.Logger

	mu    sync.Mutex
	cache map[int64]*Compiled
}

const cacheSize = 2048

func (h *Handler) compiled(id int64, raw string) (*Compiled, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.cache[id]; ok {
		return c, nil
	}
	c, err := Compile(raw)
	if err != nil {
		return nil, err
	}
	if h.cache == nil || len(h.cache) >= cacheSize {
		h.cache = map[int64]*Compiled{}
	}
	h.cache[id] = c
	return c, nil
}

// ServeHTTP dispatches by Host.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := NormalizeHost(r.Host)
	kind, name, pr := ParseHost(host, h.BaseDomain)
	ctx := r.Context()
	switch kind {
	case HostBase:
		h.API.ServeHTTP(w, r)
		return
	case HostInvalid:
		builtin404(w, r)
		return
	case HostProduction:
		row, err := h.Store.ResolveProductionByName(ctx, name)
		h.serveResolved(w, r, err, row.Name, row.DeploymentID, row.Config, false)
		return
	case HostPreview:
		row, err := h.Store.ResolvePreviewByName(ctx, db.ResolvePreviewByNameParams{Name: name, Number: int64(pr)})
		h.serveResolved(w, r, err, row.Name, row.DeploymentID, row.Config, true)
		return
	}
	if h.APIHosts[host] {
		h.API.ServeHTTP(w, r)
		return
	}
	row, err := h.Store.ResolveProductionByDomain(ctx, host)
	if store.IsNotFound(err) && (!strings.Contains(host, ".") || net.ParseIP(host) != nil) {
		// Direct access by IP or a single-label name (localhost, a compose service name): the
		// container healthcheck or a CLI on the same host/network. Custom domains always contain a dot.
		h.API.ServeHTTP(w, r)
		return
	}
	h.serveResolved(w, r, err, row.Name, row.DeploymentID, row.Config, false)
}

func (h *Handler) serveResolved(w http.ResponseWriter, r *http.Request, err error, name string, depID int64, rawCfg string, preview bool) {
	if err != nil {
		if !store.IsNotFound(err) {
			h.Log.Error("resolving site", "host", r.Host, "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		builtin404(w, r)
		return
	}
	cfg, err := h.compiled(depID, rawCfg)
	if err != nil {
		h.Log.Error("compiling deployment config", "deployment", depID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.ServeSite(w, r, &Site{ProjectName: name, DeploymentID: depID, Preview: preview, Config: cfg})
}

// DeploymentDir returns the directory of a deployment.
func DeploymentDir(dataDir string, id int64) string {
	return filepath.Join(dataDir, "deployments", strconv.FormatInt(id, 10))
}

// ServeSite resolves the request path in the order of spec 4.5 and serves the result.
func (h *Handler) ServeSite(w http.ResponseWriter, r *http.Request, s *Site) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	reqPath := r.URL.Path
	if !strings.HasPrefix(reqPath, "/") {
		reqPath = "/" + reqPath
	}
	if strings.ContainsRune(reqPath, 0) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cfg := s.Config
	h.applyHeaders(w, s, reqPath)

	// 1. Redirect rules, first match wins.
	for _, rd := range cfg.redirects {
		if params, ok := rd.pattern.Match(reqPath); ok {
			target := repoconfig.Expand(rd.to, params)
			if r.URL.RawQuery != "" && !strings.Contains(target, "?") {
				target += "?" + r.URL.RawQuery
			}
			w.Header().Set("Location", target)
			w.WriteHeader(rd.status)
			return
		}
	}

	root := DeploymentDir(h.DataDir, s.DeploymentID)
	clean := path.Clean(reqPath)

	// 2. Exact file, or directory (slash redirect / index.html).
	if fi, err := os.Lstat(fsPath(root, clean)); err == nil {
		switch {
		case fi.IsDir():
			if !strings.HasSuffix(reqPath, "/") {
				target := (&url.URL{Path: clean + "/"}).EscapedPath()
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				// target is a cleaned, escaped same-site path: path.Clean collapses "//", so it can't
				// become a protocol-relative URL.
				http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // G710, see above
				return
			}
			if serveFile(w, r, s, root, path.Join(clean, "index.html"), http.StatusOK) {
				return
			}
		case fi.Mode().IsRegular() && !strings.HasSuffix(reqPath, "/"):
			if serveFile(w, r, s, root, clean, http.StatusOK) {
				return
			}
		}
	}

	ext := path.Ext(path.Base(clean))
	// 3. Clean URLs: /about → /about.html.
	if cfg.Repo.CleanURLsEnabled() && ext == "" && clean != "/" && !strings.HasSuffix(reqPath, "/") {
		if serveFile(w, r, s, root, clean+".html", http.StatusOK) {
			return
		}
	}
	// 4. SPA fallback for extension-less paths.
	if cfg.Repo.SPA && ext == "" {
		if serveFile(w, r, s, root, "/index.html", http.StatusOK) {
			return
		}
	}
	// 5. Custom 404.
	if serveFile(w, r, s, root, "/"+strings.TrimPrefix(cfg.Repo.NotFoundPage(), "/"), http.StatusNotFound) {
		return
	}
	// 6. Built-in 404.
	builtin404(w, r)
}

func fsPath(root, cleanURLPath string) string {
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(cleanURLPath, "/")))
}

// applyHeaders sets defaults, then repo header rules (later rules win), then forced headers.
func (h *Handler) applyHeaders(w http.ResponseWriter, s *Site, reqPath string) {
	hd := w.Header()
	hd.Set("Cache-Control", "public, max-age=0, must-revalidate")
	hd.Set("X-Content-Type-Options", "nosniff")
	for _, rule := range s.Config.headers {
		if _, ok := rule.pattern.Match(reqPath); ok {
			for k, v := range rule.set {
				hd.Set(k, v)
			}
		}
	}
	if s.Preview {
		hd.Set("X-Robots-Tag", "noindex")
	}
}

// serveFile serves a regular file from the deployment. It returns false if the file doesn't exist.
func serveFile(w http.ResponseWriter, r *http.Request, s *Site, root, urlPath string, status int) bool {
	p := fsPath(root, path.Clean(urlPath))
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	hd := w.Header()
	if hd.Get("Content-Type") == "" {
		ct := mime.TypeByExtension(path.Ext(p))
		if ct == "" {
			ct = "application/octet-stream"
		}
		hd.Set("Content-Type", ct)
	}
	if hd.Get("ETag") == "" {
		hd.Set("ETag", fmt.Sprintf(`"%x-%x-%x"`, s.DeploymentID, fi.Size(), fi.ModTime().UnixNano()))
	}
	if status == http.StatusOK {
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return true
	}
	hd.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	hd.Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, f)
	}
	return true
}

const notFoundPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>404 Not Found</title>
<style>body{font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;margin:0;color:#333}main{text-align:center}h1{font-size:3rem;margin:0}</style>
</head><body><main><h1>404</h1><p>There's nothing here.</p></main></body></html>
`

func builtin404(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, notFoundPage)
	}
}

// Exists reports whether a host should get a certificate (spec 4.4): the base domain, existing
// projects and previews, and verified custom domains.
func Exists(ctx context.Context, st *store.Store, base, host string, extra map[string]bool) (bool, error) {
	host = NormalizeHost(host)
	if extra[host] {
		return true, nil
	}
	kind, name, pr := ParseHost(host, base)
	switch kind {
	case HostBase:
		return true, nil
	case HostProduction:
		n, err := st.ProjectNameExists(ctx, name)
		return n > 0, err
	case HostPreview:
		n, err := st.PreviewExists(ctx, db.PreviewExistsParams{Name: name, Number: int64(pr)})
		return n > 0, err
	case HostOther:
		_, err := st.GetVerifiedDomain(ctx, host)
		if store.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
	return false, nil
}
