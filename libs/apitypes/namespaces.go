package apitypes

import "time"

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
	Namespace string `json:"namespace"`
	Forge     string `json:"forge"`
	Path      string `json:"path"`
	ID        string `json:"id"`
	Kind      string `json:"kind"` // NamespaceUser | NamespaceOrg
	// EnabledBy is the first account that enabled it (for display only); EnabledByName is empty
	// when that account was removed since.
	EnabledBy     *int64            `json:"enabled_by,omitempty"`
	EnabledByName string            `json:"enabled_by_name,omitempty"`
	EnabledAt     time.Time         `json:"enabled_at"`
	Members       []NamespaceMember `json:"members"`
	// Result is set by POST: enabled, joined or already_member.
	Result string `json:"result,omitempty"`
}

// NamespaceMember is a forge identity that proved it owns/administers the namespace.
type NamespaceMember struct {
	Identity    string    `json:"identity"` // <host>/<username>
	AccountID   int64     `json:"account_id"`
	AccountName string    `json:"account_name"`
	Status      string    `json:"status"` // owner | not_owner | unverified
	JoinedAt    time.Time `json:"joined_at"`
}

// MembershipChange is returned when members leave or are removed.
type MembershipChange struct {
	Namespace string `json:"namespace"`
	Members   int    `json:"members"`  // members left
	Orphaned  bool   `json:"orphaned"` // an org with no members left
	Disabled  bool   `json:"disabled"` // a personal namespace lost its member and was disabled
}

// NamespaceEnableRequest enables or joins a namespace (POST NamespacesPath).
type NamespaceEnableRequest struct {
	Namespace string `json:"namespace"` // <host>/<path>
}

// NamespaceDisabled is returned by DELETE NamespacePath. Fields are in JSON key order, like the
// map the server encodes today.
type NamespaceDisabled struct {
	DeletedProjects int    `json:"deleted_projects"`
	Disabled        string `json:"disabled"` // the namespace, as given in the path
}
