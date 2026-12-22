// Package webui serves an embedded Angular build: its compiled assets, and index.html for the routes the
// app knows. Everything else is a 404, so an app can never answer for an API route, an OAuth callback or a
// deployed site.
package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// App is one embedded web application.
type App struct {
	label  string
	prefix string
	route  func(path string) bool
	policy string
	bundle *bundle // nil when the app was not built
}

// New prepares the app whose build output is in dist/app of files. It answers below prefix; route reports
// which paths are client-side routes, and label names the app in the message shown without a build.
func New(files fs.FS, label, prefix string, route func(path string) bool) *App {
	a := &App{label: label, prefix: prefix, route: route, policy: contentSecurityPolicy, bundle: load(files)}
	if a.bundle != nil {
		// Angular emits an integrity map for lazy chunks. Bind the exception to the exact embedded bytes.
		if match := importMap.FindSubmatch(a.bundle.index.body); match != nil {
			digest := sha256.Sum256(match[1])
			a.policy = strings.Replace(a.policy, "script-src 'self'", "script-src 'self' 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'", 1)
		}
	}
	return a
}

var importMap = regexp.MustCompile(`(?s)<script type="importmap">([^<]+)</script>`)

// Built reports whether the binary embeds a build of the app.
func (a *App) Built() bool { return a.bundle != nil }

// ServeHTTP expects the full request path, starting with the prefix.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w.Header(), a.policy)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		plain(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, a.prefix)
	switch {
	case !ok:
	case a.route(r.URL.Path):
		if a.bundle == nil {
			plain(w, http.StatusServiceUnavailable, "the "+a.label+" page is not available: this server was built without its web assets")
			return
		}
		// The page itself is never cached: it carries no secrets, but people sign in on it.
		w.Header().Set("Cache-Control", "private, no-store")
		serve(w, r, a.bundle.index)
		return
	case a.bundle != nil && a.bundle.files[name] != nil:
		file := a.bundle.files[name]
		if file.immutable {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		serve(w, r, file)
		return
	}
	plain(w, http.StatusNotFound, "not found")
}

type asset struct {
	body        []byte
	contentType string
	etag        string
	immutable   bool
}

type bundle struct {
	index *asset
	files map[string]*asset // relative to the prefix, without a leading slash
}

// hashed matches the content-hashed file names of Angular's production build (main-SL7N2UBM.js).
var hashed = regexp.MustCompile(`-[A-Za-z0-9_-]{8}\.(js|css|woff2?|png|svg|jpg|webp)$`)

// load reads the build output in dist/app. It returns nil when there is none.
func load(fsys fs.FS) *bundle {
	sub, err := fs.Sub(fsys, "dist/app")
	if err != nil {
		return nil
	}
	b := &bundle{files: map[string]*asset{}}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		ct := mime.TypeByExtension(path.Ext(p))
		if ct == "" {
			ct = http.DetectContentType(body)
		}
		a := &asset{
			body:        body,
			contentType: ct,
			etag:        `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`,
			immutable:   hashed.MatchString(p),
		}
		if p == "index.html" {
			b.index = a
			return nil
		}
		b.files[p] = a
		return nil
	})
	if err != nil || b.index == nil {
		return nil
	}
	return b
}

func serve(w http.ResponseWriter, r *http.Request, a *asset) {
	w.Header().Set("Content-Type", a.contentType)
	w.Header().Set("ETag", a.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
}

func plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}

// contentSecurityPolicy allows only the embedded bundle. Angular adds component styles at runtime,
// hence 'unsafe-inline' for styles; scripts stay limited to the same origin.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; manifest-src 'self'; " +
	"form-action 'self'; frame-ancestors 'none'; base-uri 'self'"

func setSecurityHeaders(h http.Header, policy string) {
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
}
