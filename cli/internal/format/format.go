// Package format renders API values for people, the same way in CLI output and in the TUI.
package format

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// SHALength is how many characters of a commit SHA are shown.
const SHALength = 12

// Date shows a time in the local zone to the minute, "-" when unset.
func Date(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

// DateP is Date for optional times.
func DateP(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return Date(*t)
}

// ShortSHA shortens a commit SHA to SHALength, "-" when unset.
func ShortSHA(sha string) string {
	if sha == "" {
		return "-"
	}
	if len(sha) > SHALength {
		sha = sha[:SHALength]
	}
	return Printable(sha)
}

// Bytes shows a size in binary units ("1.5 MiB").
func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// AccountLabel shows an account by name; "(removed)" when it no longer exists, "-" when there's none.
func AccountLabel(id *int64, name string) string {
	switch {
	case name != "":
		return name
	case id != nil:
		return "(removed)"
	}
	return "-"
}

// PreviewName is how a preview is shown: "pr-<n>".
func PreviewName(n int64) string { return apitypes.PreviewEnvironment(n) }

// TokenScopes is a project token's scopes for tables: "preview:read,preview:deploy", plus the PR it is
// bound to.
func TokenScopes(t apitypes.ProjectToken) string {
	s := strings.Join(t.Scopes, ",")
	if s == "" {
		s = "-"
	}
	if t.Preview != nil {
		s += " (" + PreviewName(*t.Preview) + ")"
	}
	return s
}

// TokenScopesLong is a project token's scopes for sentences.
func TokenScopesLong(t apitypes.ProjectToken) string {
	s := strings.Join(t.Scopes, ", ")
	if s == "" {
		s = "no scopes"
	}
	if t.Preview != nil {
		s += ", only " + PreviewName(*t.Preview)
	}
	return s
}

// ---- access ----

// accessSources names where an inherited mode comes from.
var accessSources = map[string]string{
	apitypes.AccessSourceServer:  "server default",
	apitypes.AccessSourceProject: "project",
	apitypes.AccessSourcePreview: "this preview",
}

// Access shows an environment's effective access with its source: "private", "public (server
// default)", "password (pending)". nil (an older server) is "-".
func Access(a *apitypes.EnvironmentAccess) string {
	if a == nil {
		return "-"
	}
	s := a.Effective
	if a.Configured == apitypes.AccessInherit || a.Configured == "" {
		s += " (" + cmp.Or(accessSources[a.Source], a.Source) + ")"
	}
	if a.Pending {
		s += " (pending)"
	}
	return s
}

// RepoVisibility describes whether a repository is private.
func RepoVisibility(private bool) string {
	if private {
		return "private"
	}
	return "public"
}

// AccessLong describes an environment's access for detail views, e.g. "private, set on this
// project" or "public, inherited from the server default".
func AccessLong(a *apitypes.EnvironmentAccess) string {
	if a == nil {
		return "- (the server doesn't report access)"
	}
	var s string
	switch {
	case a.Configured != apitypes.AccessInherit && a.Configured != "":
		s = a.Effective + ", set here"
	case a.Source == apitypes.AccessSourceProject:
		s = a.Effective + ", inherited from the project"
	default:
		s = a.Effective + ", inherited from the server default"
	}
	if a.Pending {
		s += "; pending until the first deploy"
		if a.PendingExpiresAt != nil {
			s += ", expires " + Date(*a.PendingExpiresAt)
		}
	}
	return s
}

// AccessWarnings returns the warnings of every given environment, each once.
func AccessWarnings(as ...*apitypes.EnvironmentAccess) []string {
	var out []string
	for _, a := range as {
		if a == nil {
			continue
		}
		for _, w := range a.Warnings {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// Identities lists identities as "host/username, …".
func Identities(ids []apitypes.Identity) string {
	refs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = id.Ref()
	}
	return strings.Join(refs, ", ")
}

// ---- namespaces ----

// MemberFlag is a member's warning, or "".
func MemberFlag(m apitypes.NamespaceMember) string {
	switch m.Status {
	case apitypes.MemberNotOwner:
		return "⚠ no longer owner"
	case apitypes.MemberUnverified:
		return "⚠ unverified"
	}
	return ""
}

// Members renders a members column: how many there are, or a warning when there are none.
func Members(n apitypes.Namespace) string {
	switch n.MemberCount {
	case 0:
		return "⚠ no members"
	case 1:
		return "1 member"
	}
	return fmt.Sprintf("%d members", n.MemberCount)
}

// RegistrationState says whether a discovered repository can be registered, or why not.
func RegistrationState(r wire.Repository) string {
	if r.Reason == nil {
		return "available"
	}
	switch *r.Reason {
	case wire.RegistrationBlockAlreadyRegistered:
		return "registered"
	case wire.RegistrationBlockAdminRequired:
		return "needs repository admin"
	case wire.RegistrationBlockNamespaceDisabled:
		return "namespace not enabled"
	}
	return string(*r.Reason)
}

// EnableMessage describes what enabling a namespace did.
func EnableMessage(n apitypes.Namespace) string {
	switch n.Result {
	case apitypes.NamespaceJoined:
		return fmt.Sprintf("Joined %s, which has %s now.", n.Namespace, Members(n))
	case apitypes.NamespaceAlreadyMember:
		return fmt.Sprintf("You're already a member of %s.", n.Namespace)
	}
	return fmt.Sprintf("Enabled %s (%s). Its repositories can now deploy.", n.Namespace, n.Kind)
}

// MembershipMessage adds what's left of a namespace after members left to done.
func MembershipMessage(done string, c apitypes.MembershipChange) string {
	switch {
	case c.Disabled:
		return done + " It was a personal namespace, so it's disabled now."
	case c.Orphaned:
		return done + " It has no members left: it keeps deploying, but nobody here vouches for it until an owner joins."
	}
	return done
}

// ---- projects ----

// ProjectWarning is the project's warning for lists, or "".
func ProjectWarning(p apitypes.Project) string {
	if p.Namespace == "" || p.NamespaceEnabled {
		return ""
	}
	return "⚠ " + p.Namespace + " not enabled"
}

// NamespaceState shows the project's namespace, and whether it's enabled.
func NamespaceState(p apitypes.Project) string {
	if p.NamespaceEnabled || p.Namespace == "" {
		return p.Namespace
	}
	return p.Namespace + " (⚠ not enabled: deploys are rejected)"
}

// ActiveDeployment shows the project's active production deployment.
func ActiveDeployment(p apitypes.Project) string {
	if p.ActiveDeployment == nil {
		return "- (no production deploy yet)"
	}
	return fmt.Sprint(*p.ActiveDeployment)
}

// DomainStates returns one summary per custom domain, or a placeholder when none are configured.
func DomainStates(ds []apitypes.Domain) []string {
	if len(ds) == 0 {
		return []string{"-"}
	}
	out := make([]string, len(ds))
	for i, d := range ds {
		status := DomainStatus(d)
		if d.Verified && d.TLS != nil {
			status += ", TLS " + TLSState(*d.TLS)
		}
		out[i] = d.Domain + " (" + status + ")"
	}
	return out
}

// DomainChecked describes when DNS was last checked.
func DomainChecked(d apitypes.Domain) string {
	if d.CheckedAt == nil {
		return "not checked yet"
	}
	return "last checked " + Date(*d.CheckedAt)
}

// DomainSteps are the DNS records a custom domain still needs, one instruction each.
// serverAddresses are the IPs its A/AAAA records must point at (DomainStatus.ServerAddresses).
func DomainSteps(d apitypes.Domain, serverAddresses []string) []string {
	var steps []string
	if d.NeedsTXT {
		steps = append(steps, fmt.Sprintf("Add the TXT record %s = %q.", d.TXTRecord, d.TXTValue))
	}
	if d.NeedsRouting {
		steps = append(steps, apitypes.RoutingStep(d.Domain, d.CNAMETarget, serverAddresses))
	}
	return steps
}

// DomainVerification distinguishes a failed recheck from a claim that never verified.
func DomainVerification(d apitypes.Domain) string {
	if !d.Verified {
		return "not verified"
	}
	if d.FailingSince != nil {
		return "active but DNS check failed"
	}
	return "verified"
}

// DomainStatus is a custom domain's state in a few words.
func DomainStatus(d apitypes.Domain) string {
	s := DomainVerification(d)
	if d.Primary {
		s = "primary, " + s
	}
	return s
}

// ---- deployments ----

// pullRef is the ref of a pull or merge request. The server and the dashboard know the same ones.
var pullRef = regexp.MustCompile(`^refs/(?:pull/([1-9][0-9]{0,18})/(?:head|merge)|merge-requests/([1-9][0-9]{0,18})/(?:head|merge|train))$`)

// Ref shows a full Git ref by its short name: "main", "v1.2" or "PR 42". Any other stays as it is.
func Ref(ref string) string {
	ref = Printable(ref)
	for _, prefix := range []string{"refs/heads/", "refs/tags/"} {
		if name, ok := strings.CutPrefix(ref, prefix); ok && name != "" {
			return name
		}
	}
	if m := pullRef.FindStringSubmatch(ref); m != nil {
		return "PR " + cmp.Or(m[1], m[2])
	}
	return ref
}

// Run labels a CI run by its number, or by its ID on forges without one (GitLab); "" without either.
func Run(ci *apitypes.DeploymentCI) string {
	if ci == nil {
		return ""
	}
	if n := cmp.Or(ci.RunNumber, ci.RunID); n != "" {
		return "#" + n
	}
	return ""
}

// TriggeredBy is who or what started a deployment: the actor of its CI run or a project token. "" when
// only a CI identity is known.
func TriggeredBy(d apitypes.Deployment) string {
	if d.CI != nil && d.CI.Actor != "" {
		return d.CI.Actor
	}
	if id, ok := strings.CutPrefix(d.CreatedBy, "token:"); ok {
		return "project token " + id
	}
	if strings.HasPrefix(d.CreatedBy, oidcCreator) {
		return ""
	}
	return d.CreatedBy
}

// oidcCreator starts a deployment's creator when CI deployed with an identity token; its subject follows.
const oidcCreator = "oidc:"

// Field is a line of a detail view. URL is the page its value leads to; "" for plain text.
type Field struct{ Name, Value, URL string }

// DeploymentFields are a deployment's details, without those that have no value.
func DeploymentFields(d apitypes.Deployment) []Field {
	ci := apitypes.DeploymentCI{}
	if d.CI != nil {
		ci = *d.CI
	}
	if subject, ok := strings.CutPrefix(d.CreatedBy, oidcCreator); ok && ci.Subject == "" {
		ci.Subject = subject // all that is known of a deployment from before the server recorded the run
	}
	pr := ""
	if n, ok := apitypes.ParsePreviewEnvironment(d.Environment); ok {
		pr = fmt.Sprintf("PR %d", n)
	}
	fields := []Field{
		{Name: "Deployment", Value: strconv.FormatInt(d.ID, 10)},
		{Name: "Environment", Value: d.Environment},
		{Name: "Status", Value: d.Status},
		{Name: "Pull request", Value: pr, URL: d.Links.PullRequest},
		{Name: "Commit", Value: d.CommitSHA, URL: d.Links.Commit},
		{Name: "Ref", Value: Ref(d.Ref), URL: d.Links.Ref},
		{Name: "CI run", Value: Run(d.CI), URL: d.Links.Run},
		{Name: "Workflow", Value: ci.Workflow, URL: d.Links.Workflow},
		{Name: "Triggered by", Value: TriggeredBy(d), URL: d.Links.Actor},
		{Name: "CI issuer", Value: ci.Issuer},
		{Name: "CI subject", Value: ci.Subject},
		{Name: "CI event", Value: ci.Event},
		{Name: "Files", Value: fmt.Sprintf("%d (%s)", d.Files, Bytes(d.Bytes))},
		{Name: "Created", Value: Date(d.CreatedAt)},
	}
	for i := range fields {
		fields[i].Value = Printable(fields[i].Value)
	}
	return slices.DeleteFunc(fields, func(f Field) bool { return f.Value == "" })
}

// ---- text ----

// Match reports whether every whitespace-separated term of filter occurs in one of the fields,
// ignoring case. An empty filter matches everything.
func Match(filter string, fields ...string) bool {
	hay := strings.ToLower(strings.Join(fields, " "))
	for _, t := range strings.Fields(strings.ToLower(filter)) {
		if !strings.Contains(hay, t) {
			return false
		}
	}
	return true
}

// Truncate shortens s to at most width terminal cells, ending in "…" when it was cut. Widths
// below 2 leave s as is.
func Truncate(s string, width int) string {
	if width <= 1 {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// Printable makes text that others chose safe to show on one line of a terminal. A deployer picks the
// commit and ref freely, so they may contain escape sequences or reorder the text around them.
func Printable(s string) string {
	return PrintableText(strings.NewReplacer("\n", " ", "\t", " ").Replace(s))
}

// PrintableText is Printable for a text of several lines: it keeps line breaks and tabs.
func PrintableText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// DeploymentFile is how a list shows a file or folder of a deployment by its name or path, and its size.
func DeploymentFile(f apitypes.DeploymentFile, name string) (shown, size string) {
	if f.Type == wire.DeploymentFileTypeDirectory {
		return name + "/", "-"
	}
	if f.Size == nil {
		return name, "-"
	}
	return name, Bytes(*f.Size)
}

// Impact summarizes what removing an account does to its project tokens and namespaces.
func Impact(items []wire.Impact) string {
	tokens := 0
	byAction := map[wire.ImpactAction][]string{}
	for _, i := range items {
		switch i.Kind {
		case wire.ImpactKindToken:
			tokens++
		case wire.ImpactKindNamespace:
			byAction[i.Action] = append(byAction[i.Action], i.Name)
		}
	}
	var parts []string
	if tokens > 0 {
		parts = append(parts, fmt.Sprintf("Revokes %d project token(s) they created.", tokens))
	}
	for _, a := range []struct {
		action wire.ImpactAction
		text   string
	}{
		{wire.ImpactActionDisable, "Disables personal namespace(s) %s."},
		{wire.ImpactActionOrphan, "Leaves %s without members (they keep deploying)."},
		{wire.ImpactActionLeave, "Ends their membership of %s."},
	} {
		if names := byAction[a.action]; len(names) > 0 {
			parts = append(parts, fmt.Sprintf(a.text, strings.Join(names, ", ")))
		}
	}
	if len(parts) == 0 {
		return "No project tokens or namespaces are affected."
	}
	return strings.Join(parts, " ")
}
