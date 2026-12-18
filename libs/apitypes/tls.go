package apitypes

import "time"

// States of a managed certificate (TLSStatus.State).
const (
	TLSReady        = "ready"         // a currently valid certificate is loaded and its DNS records are in place
	TLSPending      = "pending"       // being provisioned, or waiting for the next attempt after no failure
	TLSFailed       = "failed"        // the last attempt failed, see LastError and NextAttempt
	TLSNotRequested = "not_requested" // nothing needs the certificate yet, e.g. a project without previews
)

// TLSStatus is the coverage of one certificate name, e.g. "*.docs.pages.example.com". The errors
// are safe to show: they never contain credentials or raw ACME payloads.
type TLSStatus struct {
	Hostname  string     `json:"hostname"`
	State     string     `json:"state"` // TLSReady | TLSPending | TLSFailed | TLSNotRequested
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// LastError is the last provisioning failure, including DNS conflicts.
	LastError string `json:"last_error,omitempty"`
	// RenewalError is set when renewing fails, even while the current certificate is still valid.
	RenewalError string     `json:"renewal_error,omitempty"`
	NextAttempt  *time.Time `json:"next_attempt,omitempty"`
}

// TLSInventory lists the certificates the server needs (GET TLSPath). It's empty on a server that
// serves local HTTP and manages no certificates.
type TLSInventory struct {
	Certificates []TLSStatus `json:"certificates"`
}

// TLSRetryRequest names the certificate to reconcile now (POST TLSRetryPath).
type TLSRetryRequest struct {
	Hostname string `json:"hostname"`
}
