package apitypes

import "github.com/forge-pages/forge-pages/libs/wire"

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

// Namespace is an enabled namespace. EnabledBy is the first account that enabled it (for display only);
// EnabledByName is empty when that account was removed since. Member tells whether one of the caller's
// identities is a member; lists leave it out. Result is set by POST: enabled, joined or already_member.
type Namespace = wire.Namespace

// NamespaceMember is a forge identity that proved it owns/administers the namespace.
type NamespaceMember = wire.NamespaceMember

// MembershipChange is returned when members leave or are removed.
type MembershipChange = wire.MembershipChange

// NamespaceEnableRequest enables or joins a namespace (POST NamespacesPath).
type NamespaceEnableRequest = wire.NamespaceEnableRequest

// NamespaceDisabled is returned by DELETE /namespaces/{ns}. Fields are in JSON key order, like the
// map the server encodes today.
type NamespaceDisabled = wire.NamespaceDisabled
