package apitypes

import (
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// ServerInfo is returned by GET ServerPath. Its fields are in JSON key order, like the map the
// server encodes today.
type ServerInfo = wire.ServerInfo

// Forge is a forge configured on the server, as GET ForgesPath lists it.
type Forge = wire.Forge

// ErrorResponse is the body of every error response (HTTP status ≥ 400).
type ErrorResponse struct {
	Error *apierr.Error `json:"error"`
}
