package apitypes

import (
	"net/url"
	"strconv"
	"strings"
)

// API endpoints. Paths that take parameters are built by the functions below, which escape them.
const (
	ServerPath      = "/api/v1/server"      // GET: ServerInfo
	ForgesPath      = "/api/v1/forges"      // GET: []Forge
	LoginStartPath  = "/api/v1/auth/device" // POST LoginStartRequest: LoginStart
	LoginPollPath   = "/api/v1/auth/poll"   // POST LoginPollRequest: LoginPoll
	LogoutPath      = "/api/v1/auth/logout" // POST: 204
	MePath          = "/api/v1/me"          // GET: Me
	DeploymentsPath = "/api/v1/deployments" // POST multipart (meta: DeployRequest, archive): DeployResult
	// ProjectsPath is the project collection endpoint. GET: Page[Project]; POST ProjectCreateRequest:
	// ProjectWriteResult (registers a project before its first upload).
	ProjectsPath = "/api/v1/projects"
	// NamespacesPath is the namespace collection endpoint: GET lists (Page[Namespace]), POST
	// (NamespaceEnableRequest) enables or joins (Namespace).
	NamespacesPath = "/api/v1/namespaces"
	// MembershipsPath is where namespace memberships end, see MembershipPath and MemberPath.
	MembershipsPath = "/api/v1/memberships"
	InvitesPath     = "/api/v1/invites"   // GET: Page[Invite]; POST InviteCreateRequest: Invite (with Code)
	UsersPath       = "/api/v1/users"     // GET: Page[User]
	TLSPath         = "/api/v1/tls"       // GET: Page[TLSStatus] (admins)
	TLSRetryPath    = "/api/v1/tls/retry" // POST TLSRetryRequest: TLSStatus (admins)
)

// CurrentRepoProject stands for "the repository of this CI identity or project token" in
// ProjectPreviewPath, for CI jobs that don't know their project's name.
const CurrentRepoProject = "_"

// ProjectPath escapes a project name or a forge/repository reference as one segment.
// GET: Project; PATCH ProjectPatch: ProjectWriteResult; DELETE: 204.
func ProjectPath(ref string) string { return ProjectsPath + "/" + url.PathEscape(ref) }

// ProjectDeploymentsPath lists a project's retained deployments. GET: Page[Deployment].
func ProjectDeploymentsPath(ref string) string { return ProjectPath(ref) + "/deployments" }

// ProjectRollbackPath reactivates a production deployment. POST RollbackRequest: RollbackResult.
func ProjectRollbackPath(ref string) string { return ProjectPath(ref) + "/rollback" }

// ProjectPreviewsPath lists a project's previews. GET: Page[Preview].
func ProjectPreviewsPath(ref string) string { return ProjectPath(ref) + "/previews" }

// ProjectPreviewPath is one preview. DELETE: PreviewDeleted.
func ProjectPreviewPath(ref string, number int64) string {
	return ProjectPreviewsPath(ref) + "/" + strconv.FormatInt(number, 10)
}

// ProjectAccessPath is a project's access configuration. GET: ProjectAccess.
func ProjectAccessPath(ref string) string { return ProjectPath(ref) + "/access" }

// ProjectProductionAccessPath sets production's access (admins). PUT AccessUpdate: AccessResult.
func ProjectProductionAccessPath(ref string) string { return ProjectAccessPath(ref) + "/production" }

// ProjectPreviewDefaultAccessPath sets the preview default (admins). PUT AccessUpdate: AccessResult.
func ProjectPreviewDefaultAccessPath(ref string) string { return ProjectAccessPath(ref) + "/previews" }

// ProjectPreviewAccessPath is one PR's access, also before its first deploy. GET: PreviewAccess;
// PUT AccessUpdate (writers): AccessResult.
func ProjectPreviewAccessPath(ref string, number int64) string {
	return ProjectPreviewPath(ref, number) + "/access"
}

// ProjectTokensPath lists and creates a repository's project tokens; ref may name a repository
// without a project yet (<host>/<owner>/<repo>). GET: Page[DeployToken]; POST TokenCreateRequest:
// DeployToken (with Token).
func ProjectTokensPath(ref string) string { return ProjectPath(ref) + "/tokens" }

// TokenPath is one project token. DELETE: 204.
func TokenPath(id int64) string { return "/api/v1/tokens/" + strconv.FormatInt(id, 10) }

// ProjectDomainPath is a project's custom domain. GET: DomainStatus.
func ProjectDomainPath(ref string) string { return ProjectPath(ref) + "/domain" }

// ProjectDomainRecheckPath checks the custom domain's DNS now. POST: DomainStatus.
func ProjectDomainRecheckPath(ref string) string { return ProjectDomainPath(ref) + "/recheck" }

// NamespacePath is one enabled namespace (<host>/<path>). GET: Namespace. DELETE:
// NamespaceDisabled; with deleteProjects, its projects are deleted too.
func NamespacePath(ns string, deleteProjects bool) string {
	p := NamespacesPath + "/" + EscapeSegments(ns)
	if deleteProjects {
		p += "?delete_projects=true"
	}
	return p
}

// MembershipPath ends your identities' membership of a namespace. DELETE: MembershipChange.
func MembershipPath(ns string) string { return MembershipsPath + "/" + EscapeSegments(ns) }

// MemberPath removes one member identity (<host>/<username>) from a namespace (admins).
// DELETE: MembershipChange.
func MemberPath(ns, identity string) string {
	return MembershipPath(ns) + "?identity=" + url.QueryEscape(identity)
}

// InvitePath is one invite. DELETE: 204.
func InvitePath(id int64) string { return InvitesPath + "/" + strconv.FormatInt(id, 10) }

// UserPath is one account. PATCH UserPatch: Account; DELETE: 204.
func UserPath(id int64) string { return UsersPath + "/" + strconv.FormatInt(id, 10) }

// MeIdentityPath is one of your own forge identities. DELETE: Identity.
func MeIdentityPath(id int64) string { return MePath + "/identities/" + strconv.FormatInt(id, 10) }

// EscapeSegments escapes each segment of a slash-separated path such as a namespace, keeping
// the slashes; leading and trailing slashes are dropped.
func EscapeSegments(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
