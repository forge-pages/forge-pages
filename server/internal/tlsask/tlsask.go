// Package tlsask implements the internal /tls/ask endpoint Caddy calls before issuing an
// on-demand certificate (spec 4.4). It must only be reachable on the internal listener.
package tlsask

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/forge-pages/forge-pages/server/internal/hosts"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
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
	ok, err := Exists(r.Context(), h.Store, h.BaseDomain, domain, h.Extra)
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

// Exists reports whether a host should get a certificate (spec 4.4): the base domain, existing
// projects and previews, and verified custom domains.
func Exists(ctx context.Context, st *store.Store, base, host string, extra map[string]bool) (bool, error) {
	host = hosts.Normalize(host)
	if extra[host] {
		return true, nil
	}
	kind, name, pr := hosts.Parse(host, base)
	switch kind {
	case hosts.Base:
		return true, nil
	case hosts.Production:
		n, err := st.ProjectNameExists(ctx, name)
		return n > 0, err
	case hosts.Preview:
		n, err := st.PreviewExists(ctx, db.PreviewExistsParams{Name: name, Number: int64(pr)})
		return n > 0, err
	case hosts.Other:
		_, err := st.GetVerifiedDomain(ctx, host)
		if store.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
	return false, nil
}
