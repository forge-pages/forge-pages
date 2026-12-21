// Package managementui embeds and serves the management application.
package managementui

import (
	"embed"
	"io/fs"
	"net/http"
	"regexp"

	"github.com/forge-pages/forge-pages/server/internal/viewerui"
)

//go:embed dist
var assets embed.FS
var routes = regexp.MustCompile(`^/(login|help|about|account(/(identities|sessions))?|admin/(accounts|invites|tls(/[^/]+)?)|namespaces(/[^/]+(/[^/]+)+)?|projects(/register/new|/[^/]+(/(deployments(/[0-9]+)?|previews|domains|tokens|settings))?)?)/?$`)

func Route(path string) bool { return path == "/" || routes.MatchString(path) }
func Handler() http.Handler  { return viewerui.Application(assets, Route) }

func Built() bool { _, err := fs.Stat(assets, "dist/app/index.html"); return err == nil }
