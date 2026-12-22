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
type Identity = wire.Identity

// Me is returned by GET MePath. Admins is the number of admins, for admins only.
type Me = wire.Me

// User is an account with its identities, as GET UsersPath lists it.
type User = wire.User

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
