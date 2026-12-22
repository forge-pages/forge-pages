package apitypes

import (
	"time"

	"github.com/forge-pages/forge-pages/libs/wire"
)

// Namespace kinds.
const (
	NamespaceUser = "user" // a forge user's personal namespace
	NamespaceOrg  = "org"  // an organization or (GitLab) group
)

// Results of enabling a namespace.
const (
	NamespaceEnabled       = "enabled"
	NamespaceJoined        = "joined"
	NamespaceAlreadyMember = "already_member"
)

// Member statuses.
const (
	MemberOwner      = "owner"
	MemberNotOwner   = "not_owner"
	MemberUnverified = "unverified"
)

// Namespace is an enabled namespace.
type Namespace struct {
	Capabilities wire.Capabilities `json:"capabilities"`
	Namespace    string            `json:"namespace"`
	Forge        string            `json:"forge"`
	Path         string            `json:"path"`
	ID           string            `json:"id"`
	Kind         string            `json:"kind"` // NamespaceUser | NamespaceOrg
	// EnabledBy is the first account that enabled it (for display only); EnabledByName is empty
	// when that account was removed since.
	EnabledBy     *int64    `json:"enabled_by,omitempty"`
	EnabledByName string    `json:"enabled_by_name,omitempty"`
	EnabledAt     time.Time `json:"enabled_at"`
	MemberCount   int       `json:"member_count"`
	// Member tells whether one of the caller's identities is a member. Lists leave it out.
	Member bool `json:"member,omitempty"`
	// Result is set by POST: enabled, joined or already_member.
	Result string `json:"result,omitempty"`
}

// NamespaceMember is a forge identity that proved it owns/administers the namespace.
type NamespaceMember = wire.NamespaceMember

// MembershipChange is returned when members leave or are removed.
type MembershipChange = wire.MembershipChange

// NamespaceEnableRequest enables or joins a namespace (POST NamespacesPath).
type NamespaceEnableRequest = wire.NamespaceEnableRequest

// NamespaceDisabled is returned by DELETE /namespaces/{ns}. Fields are in JSON key order, like the
// map the server encodes today.
type NamespaceDisabled = wire.NamespaceDisabled
