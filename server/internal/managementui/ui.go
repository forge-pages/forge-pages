// Package managementui embeds and serves the management application.
package managementui

import (
	"embed"
	"net/http"
	"regexp"

	"github.com/forge-pages/forge-pages/server/internal/webui"
)

//go:embed dist
var dist embed.FS

var app = webui.New(dist, "management", "/", Route, webui.PreviewImages)

var routes = regexp.MustCompile(`^/(login|help|about|account(/(identities|sessions))?|admin/(accounts|invites|tls(/[^/]+)?)|namespaces(/[^/]+(/[^/]+)+)?|projects(/register/new|/[^/]+(/(deployments(/[0-9]+(/files)?)?|previews|domains|tokens|settings))?)?)/?$`)

// Route reports whether path is a page of the dashboard.
func Route(path string) bool { return path == "/" || routes.MatchString(path) }

// Built reports whether the binary embeds a dashboard build.
func Built() bool { return app.Built() }

// Handler serves the dashboard.
func Handler() http.Handler { return app }
