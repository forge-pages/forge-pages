package serve

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// HTTPSRedirect answers plain HTTP on a server with managed TLS (spec 10.3). It sends known hosts
// to HTTPS and everything else, including requests by IP address, gets a 404. It never serves the
// API or a site.
type HTTPSRedirect struct {
	Store      *store.Store
	BaseDomain string
	// APIHosts are hosts besides the base domain that serve the API.
	APIHosts map[string]bool
	// Port is public_url's port, empty for 443.
	Port string
	// Ready reports whether a custom domain has a usable certificate.
	Ready func(host string) bool
	Log   *slog.Logger
}

func (h *HTTPSRedirect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := hosts.Normalize(r.Host)
	target := r.URL.RequestURI()
	if !strings.HasPrefix(target, "/") { // "OPTIONS *" and CONNECT have no path to keep
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	known, err := h.known(r.Context(), host)
	if err != nil {
		h.Log.Error("redirecting to https", "host", host, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !known {
		builtin404(w, r)
		return
	}
	if h.Port != "" {
		host += ":" + h.Port
	}
	// 308 keeps the method and body, so an API client with an http:// URL still works.
	http.Redirect(w, r, "https://"+host+target, http.StatusPermanentRedirect) //nolint:gosec // G710: known hosts only; the request supplies path and query
}

// known reports whether a normalized host is served over HTTPS: the API, existing projects and
// previews, and verified custom domains with a certificate.
func (h *HTTPSRedirect) known(ctx context.Context, host string) (bool, error) {
	if h.APIHosts[host] {
		return true, nil
	}
	kind, name, pr := hosts.Parse(host, h.BaseDomain)
	switch kind {
	case hosts.Base:
		return true, nil
	case hosts.Production:
		n, err := h.Store.ProjectNameExists(ctx, name)
		return n > 0, err
	case hosts.Preview:
		n, err := h.Store.PreviewExists(ctx, db.PreviewExistsParams{Name: name, Number: int64(pr)})
		return n > 0, err
	case hosts.Other:
		if !h.Ready(host) {
			return false, nil
		}
		_, err := h.Store.GetVerifiedDomain(ctx, host)
		if store.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
	return false, nil
}
