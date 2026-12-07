// Package tlsask implements the internal /tls/ask endpoint Caddy calls before issuing an
// on-demand certificate (spec 4.4). It must only be reachable on the internal listener.
package tlsask

import (
	"log/slog"
	"net/http"

	"github.com/forge-pages/forge-pages/server/internal/serve"
	"github.com/forge-pages/forge-pages/server/internal/store"
)

// Handler approves certificates only for existing hosts.
type Handler struct {
	Store      *store.Store
	BaseDomain string
	// Extra hosts that are always approved (e.g. public_url's host if it differs from the base domain).
	Extra map[string]bool
	Log   *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	domain := r.URL.Query().Get("domain")
	if domain == "" {
		http.Error(w, "missing domain", http.StatusBadRequest)
		return
	}
	ok, err := serve.Exists(r.Context(), h.Store, h.BaseDomain, domain, h.Extra)
	if err != nil {
		h.Log.Error("tls ask", "domain", domain, "err", err)
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	if !ok {
		h.Log.Debug("tls ask denied", "domain", domain)
		http.Error(w, "unknown host", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}
