// Package viewerui embeds the viewer sign-in UI (the Angular app in web/) and serves it under /auth/viewer/.
//
// The UI is static: Go owns authentication, callbacks, authorization and session changes, and routes
// its own endpoints (/auth/viewer/api/…) before this handler. Only the known client-side routes fall back
// to the app (see webui), so it can never shadow one of those endpoints.
package viewerui

import (
	"embed"
	"net/http"
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/webui"
)

// Prefix is the path every request to Handler starts with.
const Prefix = "/auth/viewer/"

// Routes lists the client-side routes of web/projects/viewer/src/app/app.routes.ts, relative to Prefix. Only these
// paths fall back to index.html. A test keeps the two lists in sync.
var Routes = []string{"", "logout"}

// dist holds the build output of `pnpm --filter web build` in dist/app. A checkout without a web build
// still compiles: dist/README.md keeps the directory, and Handler then answers UI routes with 503.
//
//go:embed dist
var dist embed.FS

var app = webui.New(dist, "viewer sign-in", Prefix, route, webui.LocalImages)

func route(path string) bool {
	return slices.Contains(Routes, strings.TrimSuffix(strings.TrimPrefix(path, Prefix), "/"))
}

// Built reports whether the binary embeds a viewer UI build.
func Built() bool { return app.Built() }

// Handler serves the viewer UI. It expects the full request path, starting with Prefix.
func Handler() http.Handler { return app }
