// Package viewerui serves the embedded viewer sign-in UI (the Angular app in web/) under /auth/viewer/.
//
// The UI is static: Go owns authentication, callbacks, authorization and session changes, and routes
// its own endpoints (/auth/viewer/api/…) before this handler. Here only the compiled assets and the
// known client-side routes are served. Everything else, including any unknown path below the prefix,
// is a 404, so the SPA fallback can never shadow an API route, an OAuth callback or a deployed site.
package viewerui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// Prefix is the path every request to Handler starts with.
const Prefix = "/auth/viewer/"

// apiPrefix is reserved for the server's viewer endpoints; this handler never answers below it.
const apiPrefix = Prefix + "api/"

// Routes lists the client-side routes of web/src/app/app.routes.ts, relative to Prefix. Only these
// paths fall back to index.html. A test keeps the two lists in sync.
var Routes = []string{"", "logout"}

// dist holds the build output of `pnpm --filter web build` in dist/app. A checkout without a web build
// still compiles: dist/README.md keeps the directory, and Handler then answers UI routes with 503.
//
//go:embed dist
var dist embed.FS

// assets is the parsed build output, or nil when the UI was not built.
var assets = load(dist)

type asset struct {
	body        []byte
	contentType string
	etag        string
	immutable   bool
}

type bundle struct {
	index *asset
	files map[string]*asset // relative to Prefix, without a leading slash
}

// hashed matches the content-hashed file names of Angular's production build (main-SL7N2UBM.js).
var hashed = regexp.MustCompile(`-[A-Z0-9]{8}\.(js|css|woff2?|png|svg|jpg|webp)$`)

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

// Built reports whether the binary embeds a viewer UI build.
func Built() bool { return assets != nil }

// Handler serves the viewer UI. It expects the full request path, starting with Prefix.
func Handler() http.Handler { return handler(assets) }

func handler(b *bundle) http.Handler {
	routes := make(map[string]bool, len(Routes))
	for _, r := range Routes {
		routes[r] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header())
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			plain(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		p := r.URL.Path
		if !strings.HasPrefix(p, Prefix) || strings.HasPrefix(p, apiPrefix) {
			plain(w, http.StatusNotFound, "not found")
			return
		}
		rel := strings.TrimPrefix(p, Prefix)
		if routes[strings.TrimSuffix(rel, "/")] {
			if b == nil {
				plain(w, http.StatusServiceUnavailable, "the viewer sign-in page is not available: this server was built without its web assets")
				return
			}
			// The page itself is never cached: it carries no secrets, but it is an authentication page.
			w.Header().Set("Cache-Control", "private, no-store")
			serve(w, r, b.index)
			return
		}
		if b != nil {
			if a := b.files[rel]; a != nil && rel != "" && !strings.Contains(rel, "..") {
				if a.immutable {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				serve(w, r, a)
				return
			}
		}
		plain(w, http.StatusNotFound, "not found")
	})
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

func setSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
}
