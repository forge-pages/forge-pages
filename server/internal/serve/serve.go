// Package serve routes requests by Host and serves deployed sites (spec 4.1, 4.5).
package serve

import (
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
	"strconv"
	"strings"
	"sync"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/compress"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/viewer"
	"github.com/forge-pages/forge-pages/server/internal/webui"
)

// Guard decides whether a request may see an environment, see viewer.Service.Guard.
type Guard interface {
	Guard(w http.ResponseWriter, r *http.Request, env viewer.Environment) (serve, protected bool)
}

// Site is a resolved environment to serve.
type Site struct {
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
	Sites      *sitestore.Store
	Domains    *domains.Service // decides which custom domains serve and where they redirect
	BaseDomain string
	// Scheme is the scheme of redirects to a project's primary domain (default https).
	Scheme string
	// APIHosts are hosts (besides the base domain) that serve the API, e.g. public_url's host.
	APIHosts map[string]bool
	// LocalHTTP serves the API to IP addresses and single-label hosts too (spec 5.1).
	LocalHTTP bool
	API       http.Handler
	// Guard protects environments (spec 11.6): it runs after host resolution and before anything
	// the site's content or config decides. Nil serves every environment publicly.
	Guard Guard
	Log   *slog.Logger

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
	host := hosts.Normalize(r.Host)
	kind, name, pr := hosts.Parse(host, h.BaseDomain)
	ctx := r.Context()
	switch kind {
	case hosts.Base:
		h.API.ServeHTTP(w, r)
		return
	case hosts.Invalid:
		builtin404(w, r)
		return
	case hosts.Production:
		row, err := h.Store.ResolveProductionByName(ctx, name)
		h.serveResolved(w, r, resolved{err: err, host: host, projectID: row.ProjectID, deploymentID: row.DeploymentID, config: row.Config})
		return
	case hosts.Preview:
		row, err := h.Store.ResolvePreviewByName(ctx, db.ResolvePreviewByNameParams{Name: name, Number: int64(pr)})
		h.serveResolved(w, r, resolved{err: err, host: host, projectID: row.ProjectID, deploymentID: row.DeploymentID, config: row.Config, preview: pr})
		return
	}
	if h.APIHosts[host] {
		h.API.ServeHTTP(w, r)
		return
	}
	row, err := h.Store.ResolveProductionByDomain(ctx, host)
	if err == nil && !h.Domains.Ready(host) {
		err = store.ErrNotFound // verified, but withdrawn until it has a usable certificate
	}
	if err == nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		var primary db.Domain
		var ok bool
		if primary, ok, err = h.Domains.ActivePrimary(ctx, row.ProjectID); ok && primary.Domain != host {
			h.redirectToPrimary(w, r, primary.Domain)
			return
		}
	}
	if h.LocalHTTP && store.IsNotFound(err) && (!strings.Contains(host, ".") || net.ParseIP(host) != nil) {
		// Direct access by IP or a single-label name (localhost, a compose service name): the
		// container healthcheck or a CLI on the same host/network. Custom domains always contain a dot.
		h.API.ServeHTTP(w, r)
		return
	}
	h.serveResolved(w, r, resolved{err: err, host: host, projectID: row.ProjectID, deploymentID: row.DeploymentID, config: row.Config})
}

// redirectToPrimary sends a request for one of a project's other custom domains to the same
// path and query on its active primary domain (ADR-0010).
func (h *Handler) redirectToPrimary(w http.ResponseWriter, r *http.Request, primary string) {
	scheme := h.Scheme
	if scheme == "" {
		scheme = "https"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, scheme+"://"+primary+r.URL.RequestURI(), http.StatusFound) //nolint:gosec // G710: the host is the project's active primary domain; the request only supplies path and query
}

// resolved is the outcome of looking up the environment a host serves.
type resolved struct {
	err          error // store.ErrNotFound when the host serves nothing
	host         string
	projectID    int64
	deploymentID int64
	config       string // the deployment's repo config, as stored
	preview      int    // the PR number of a preview, 0 for production
}

func (h *Handler) serveResolved(w http.ResponseWriter, r *http.Request, res resolved) {
	if res.err != nil {
		if !store.IsNotFound(res.err) {
			h.Log.Error("resolving site", "host", r.Host, "err", res.err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		builtin404(w, r)
		return
	}
	if h.Guard != nil {
		serve, protected := h.Guard.Guard(w, r, viewer.Environment{Host: res.host, ProjectID: res.projectID, Preview: res.preview})
		if !serve {
			return
		}
		if protected {
			w = &protectedWriter{ResponseWriter: w}
		}
	}
	cfg, err := h.compiled(res.deploymentID, res.config)
	if err != nil {
		h.Log.Error("compiling deployment config", "deployment", res.deploymentID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.ServeSite(w, r, &Site{DeploymentID: res.deploymentID, Preview: res.preview > 0, Config: cfg})
}

// protectedWriter forces the headers of protected environments onto every response, over the
// defaults, repo header rules and error pages.
type protectedWriter struct {
	http.ResponseWriter
	done bool
}

func (p *protectedWriter) WriteHeader(status int) {
	if !p.done {
		p.done = true
		viewer.SetProtectedHeaders(p.Header())
	}
	p.ResponseWriter.WriteHeader(status)
}

func (p *protectedWriter) Write(b []byte) (int, error) {
	if !p.done {
		p.WriteHeader(http.StatusOK)
	}
	return p.ResponseWriter.Write(b)
}

func (p *protectedWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }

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

	// Every file access goes through root, which confines it to the deployment directory
	// (symlinks included) whatever the request path.
	root, err := os.OpenRoot(h.Sites.Dir(s.DeploymentID))
	if err != nil {
		h.Log.Error("opening deployment", "deployment", s.DeploymentID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer root.Close()
	clean := path.Clean(reqPath)

	// 2. Exact file, or directory (slash redirect / index.html).
	if fi, err := root.Lstat(rootName(clean)); err == nil {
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

// rootName turns a cleaned URL path into a name inside the deployment's root.
func rootName(cleanURLPath string) string {
	if name := strings.TrimPrefix(cleanURLPath, "/"); name != "" {
		return name
	}
	return "."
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
func serveFile(w http.ResponseWriter, r *http.Request, s *Site, root *os.Root, urlPath string, status int) bool {
	p := rootName(path.Clean(urlPath))
	fi, err := root.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := root.Open(p)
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
	// The same file is sent compressed, with a weak ETag, or as it is, with ranges.
	out := w
	encoding := compress.Negotiate(r, hd, fi.Size())
	if encoding >= 0 {
		cw := compress.NewWriter(w, encoding, status)
		defer cw.Finish(fi.Size())
		out = cw
	}
	if status == http.StatusOK {
		http.ServeContent(out, r, "", fi.ModTime(), f)
		return true
	}
	if encoding < 0 {
		hd.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	}
	hd.Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	out.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(out, f)
	}
	return true
}

const notFoundCSS = `body{font:16px/1.5 system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;margin:0;color:#333}main{text-align:center}h1{font-size:3rem;margin:0}`

const notFoundPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>404 Not Found</title>
<style>` + notFoundCSS + `</style>
</head><body><main><h1>404</h1><p>There's nothing here.</p></main></body></html>
`

func builtin404(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Content-Security-Policy", webui.StaticPolicy(notFoundCSS))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, notFoundPage)
	}
}
