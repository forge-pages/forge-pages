package apitypes

import "strings"

// The methods below render namespaces and projects for people. They are presentation, which
// belongs to the clients (the CLI's is cli/internal/format); they stay here only because server
// tests still call them. Remove them once no server test does; don't add callers.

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

// Warning is the project's warning for lists, or "".
func (p Project) Warning() string {
	if p.Namespace == "" || p.NamespaceEnabled {
		return ""
	}
	return "⚠ " + p.Namespace + " not enabled"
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
