package api

import (
	"slices"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/domains"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// TLS reports on and retries the managed certificates. Its errors are safe to show.
type TLS interface {
	Status(hostname string) apitypes.TLSStatus
	Inventory() apitypes.TLSInventory
	Retry(hostname string) (apitypes.TLSStatus, error)
}

// projectTLS is the coverage of a project's standard production host and of its previews. Both
// are nil when the server manages no certificates.
func (a *API) projectTLS(p db.Project) (production, preview *apitypes.TLSStatus) {
	if a.TLS == nil {
		return nil, nil
	}
	prod, prev := a.TLS.Status("*."+a.Cfg.BaseDomain), a.TLS.Status("*."+a.Domains.ProjectHost(p))
	return &prod, &prev
}

// domainTLS is a custom domain's coverage. Only a verified claim has a certificate: for any other
// claim, a certificate under that name belongs to another project and isn't reported.
func (a *API) domainTLS(st domains.Status) *apitypes.TLSStatus {
	if a.TLS == nil {
		return nil
	}
	if !st.Verified {
		return &apitypes.TLSStatus{Hostname: st.Domain, State: apitypes.TLSNotRequested}
	}
	s := a.TLS.Status(st.Domain)
	if s.State == apitypes.TLSNotRequested {
		s.State = apitypes.TLSPending // just verified: every verified claim gets a certificate
	}
	return &s
}

// GET /api/v1/tls
func (a *API) tlsInventory(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	out := apitypes.TLSInventory{}
	if a.TLS != nil {
		out = a.TLS.Inventory()
	}
	if name := r.URL.Query().Get("hostname"); name != "" {
		out.Certificates = slices.DeleteFunc(slices.Clone(out.Certificates), func(c apitypes.TLSStatus) bool { return c.Hostname != name })
	}
	if out.Certificates == nil {
		out.Certificates = []apitypes.TLSStatus{}
	}
	// Only instance administrators see the inventory, so every associated project is theirs to see.
	// By default those needing attention come first, then by name.
	return page(r, out.Certificates, "attention hostname state kind project", "asc")
}

// POST /api/v1/tls/retry {"hostname": "*.docs.pages.example.com"}
func (a *API) tlsRetry(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	var body apitypes.TLSRetryRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(body.Hostname), "."))
	if name == "" {
		return nil, apierr.BadRequest("invalid_request", "hostname is required")
	}
	if a.TLS == nil {
		return nil, apierr.NotFound("unknown_certificate", "this server serves local HTTP and manages no certificates")
	}
	for _, c := range a.TLS.Inventory().Certificates {
		if c.Hostname == name {
			return a.TLS.Retry(name)
		}
	}
	return nil, apierr.NotFound("unknown_certificate", "the server needs no certificate named %q", name).
		WithHint("List the names with: git pages tls status")
}
