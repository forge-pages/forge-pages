package apitypes

import "time"

// Account roles.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Account is an account on the server.
type Account struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"` // RoleAdmin | RoleMember
	CreatedAt time.Time `json:"created_at"`
}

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
	Account
	Identities []Identity `json:"identities"`
	// PersonalNamespaces are the enabled personal namespaces of its identities.
	PersonalNamespaces []string `json:"personal_namespaces"`
}

// UserPatch changes an account's role, name or both (PATCH UserPath).
type UserPatch struct {
	Role *string `json:"role,omitempty"`
	Name *string `json:"name,omitempty"`
}

// Invite states.
const (
	InviteOpen     = "open"
	InviteRedeemed = "redeemed"
	InviteExpired  = "expired"
)

// Invite is a single-use code for a new account.
type Invite struct {
	ID     int64  `json:"id"`
	Role   string `json:"role"`
	Status string `json:"status"` // InviteOpen | InviteRedeemed | InviteExpired
	// CreatedByName and RedeemedByName are empty when that account was removed since.
	CreatedBy      *int64     `json:"created_by,omitempty"`
	CreatedByName  string     `json:"created_by_name,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	RedeemedAt     *time.Time `json:"redeemed_at,omitempty"`
	RedeemedBy     *int64     `json:"redeemed_by,omitempty"`
	RedeemedByName string     `json:"redeemed_by_name,omitempty"`
	Code           string     `json:"code,omitempty"` // only in the response that created it
}

// InviteCreateRequest creates an invite (POST InvitesPath).
type InviteCreateRequest struct {
	Expires string `json:"expires"` // a duration such as "7d"; empty: the server's default
	Admin   bool   `json:"admin"`
}
