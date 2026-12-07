package apitypes

import "github.com/forge-pages/forge-pages/libs/apierr"

// ServerInfo is returned by GET ServerPath. Its fields are in JSON key order, like the map the
// server encodes today.
type ServerInfo struct {
	Audience   string `json:"audience"`
	BaseDomain string `json:"base_domain"`
	PublicURL  string `json:"public_url"`
	Unclaimed  bool   `json:"unclaimed"` // nobody has logged in yet: the next login becomes admin
	Version    string `json:"version"`
}

// Forge is a forge configured on the server, as GET ForgesPath lists it.
type Forge struct {
	Host       string `json:"host"`
	Type       string `json:"type"`  // github | gitlab | forgejo
	Login      bool   `json:"login"` // an OAuth app is configured: accounts can log in with it
	DeviceFlow bool   `json:"device_flow"`
	OIDC       bool   `json:"oidc"`
}

// ErrorResponse is the body of every error response (HTTP status ≥ 400).
type ErrorResponse struct {
	Error *apierr.Error `json:"error"`
}
