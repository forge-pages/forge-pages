package apitypes

import (
	"github.com/forge-pages/forge-pages/libs/wire"
)

// Account roles.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Account is an account on the server.
type Account = wire.Account

// Identity is a forge identity linked to an account.
type Identity struct {
	ID       int64  `json:"id"`
	Forge    string `json:"forge"`
	Username string `json:"username"`
	UserID   string `json:"user_id"`
	LoggedIn bool   `json:"logged_in"` // the server holds a forge token for it
}

// Ref is the identity as <forge host>/<username>.
func (i Identity) Ref() string { return i.Forge + "/" + i.Username }

// Me is returned by GET MePath. Fields are in JSON key order, like the map the server encodes today.
type Me struct {
	Account    Account    `json:"account"`
	Admins     *int       `json:"admins,omitempty"` // the number of admins, for admins only
	Identities []Identity `json:"identities"`
}

// User is an account with its identities, as GET UsersPath lists it.
type User struct {
	Capabilities wire.Capabilities `json:"capabilities"`
	Account
	Identities []Identity `json:"identities"`
	// PersonalNamespaces are the enabled personal namespaces of its identities.
	PersonalNamespaces []string `json:"personal_namespaces"`
}

// UserPatch changes an account's role, name or both (PATCH /users/{id}).
type UserPatch = wire.UserPatch

// Invite states.
const (
	InviteOpen     = "open"
	InviteRedeemed = "redeemed"
	InviteExpired  = "expired"
)

// Invite is a single-use code for a new account.
type Invite = wire.Invite

// InviteCreateRequest creates an invite (POST InvitesPath).
type InviteCreateRequest = wire.InviteCreateRequest
