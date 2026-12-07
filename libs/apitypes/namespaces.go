package apitypes

import (
	"strings"
	"time"
)

// NamespacesPath is the namespace collection endpoint: GET lists, POST enables or joins.
const NamespacesPath = "/api/v1/namespaces"

// MembershipsPath is where namespace memberships end: DELETE MembershipsPath + "/<host>/<path>"
// leaves; with "?identity=<host>/<username>", an admin removes that member.
const MembershipsPath = "/api/v1/memberships"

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
	Kind      string `json:"kind"`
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

// Flag is the member's warning, or "".
func (m NamespaceMember) Flag() string {
	switch m.Status {
	case MemberNotOwner:
		return "⚠ no longer owner"
	case MemberUnverified:
		return "⚠ unverified"
	}
	return ""
}

// Label shows the member as "account (host/username)", with its warning.
func (m NamespaceMember) Label() string {
	s := m.AccountName + " (" + m.Identity + ")"
	if f := m.Flag(); f != "" {
		s += " " + f
	}
	return s
}

// MembersLabel renders the members column: every member, or a warning when there are none.
func (n Namespace) MembersLabel() string {
	if len(n.Members) == 0 {
		return "⚠ no members"
	}
	labels := make([]string, len(n.Members))
	for i, m := range n.Members {
		labels[i] = m.Label()
	}
	return strings.Join(labels, ", ")
}

// MembersSummary is a compact members column for narrow tables: account names only, flagged
// members first so their warnings survive truncation.
func (n Namespace) MembersSummary() string {
	if len(n.Members) == 0 {
		return "⚠ no members"
	}
	var flagged, fine []string
	for _, m := range n.Members {
		if f := m.Flag(); f != "" {
			flagged = append(flagged, m.AccountName+" "+f)
		} else {
			fine = append(fine, m.AccountName)
		}
	}
	return strings.Join(append(flagged, fine...), ", ")
}

// MembershipChange is returned when members leave or are removed.
type MembershipChange struct {
	Namespace string `json:"namespace"`
	Members   int    `json:"members"`  // members left
	Orphaned  bool   `json:"orphaned"` // an org with no members left
	Disabled  bool   `json:"disabled"` // a personal namespace lost its member and was disabled
}
