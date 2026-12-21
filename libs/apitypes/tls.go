package apitypes

import "github.com/forge-pages/forge-pages/libs/wire"

// States of a managed certificate (TLSStatus.State).
const (
	TLSReady        = "ready"         // a currently valid certificate is loaded and its DNS records are in place
	TLSPending      = "pending"       // being provisioned, or waiting for the next attempt after no failure
	TLSFailed       = "failed"        // the last attempt failed, see LastError and NextAttempt
	TLSNotRequested = "not_requested" // nothing needs the certificate yet, e.g. a project without previews
)

// Why the server needs a certificate (TLSStatus.Kind).
const (
	TLSKindServer   = "server"   // the API host, the base domain and production sites
	TLSKindPreviews = "previews" // a project's preview wildcard, see TLSStatus.Project
	TLSKindDomain   = "domain"   // a verified custom domain, see TLSStatus.Project
)

// TLSStatus is the coverage of one certificate name, e.g. "*.docs.pages.example.com". The errors
// are safe to show: they never contain credentials or raw ACME payloads.
type TLSStatus = wire.TLSStatus

// TLSInventory lists the certificates the server needs (GET TLSPath). It's empty on a server that
// serves local HTTP and manages no certificates.
type TLSInventory struct {
	Certificates []TLSStatus `json:"certificates"`
}

// TLSRetryRequest names the certificate to reconcile now (POST TLSRetryPath).
type TLSRetryRequest = wire.TLSRetryRequest

// TLSAttention ranks a certificate by how much it needs attention, lowest first: failed,
// provisioning, with an error or failing renewal, then healthy. GET TLSPath sorts by it by default.
func TLSAttention(s TLSStatus) int {
	switch {
	case s.State == TLSFailed:
		return 0
	case s.State == TLSPending:
		return 1
	case s.LastError != "" || s.RenewalError != "":
		return 2
	}
	return 3
}
