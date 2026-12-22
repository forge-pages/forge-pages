package server_test

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

const membershipsPath = "/api/v1/memberships"

// Paths of the API endpoints that take parameters, which they escape.

// projectPath escapes a project name or a forge/repository reference as one segment.
// GET: Project; PATCH ProjectPatch: ProjectWriteResult; DELETE: 204.
func projectPath(ref string) string { return apitypes.ProjectsPath + "/" + url.PathEscape(ref) }

// projectPreviewsPath lists a project's previews. GET: Page[Preview].
func projectPreviewsPath(ref string) string { return projectPath(ref) + "/previews" }

// projectPreviewPath is one preview. DELETE: PreviewDeleted.
func projectPreviewPath(ref string, number int64) string {
	return projectPreviewsPath(ref) + "/" + strconv.FormatInt(number, 10)
}

// projectAccessPath is a project's access configuration. GET: ProjectAccess.
func projectAccessPath(ref string) string { return projectPath(ref) + "/access" }

// projectProductionAccessPath sets production's access (admins). PUT AccessUpdate: AccessResult.
func projectProductionAccessPath(ref string) string { return projectAccessPath(ref) + "/production" }

// projectPreviewDefaultAccessPath sets the preview default (admins). PUT AccessUpdate: AccessResult.
func projectPreviewDefaultAccessPath(ref string) string { return projectAccessPath(ref) + "/previews" }

// projectPreviewAccessPath is one PR's access, also before its first deploy. GET: PreviewAccess;
// PUT AccessUpdate (writers): AccessResult.
func projectPreviewAccessPath(ref string, number int64) string {
	return projectPreviewPath(ref, number) + "/access"
}

// projectTokensPath lists and creates a repository's project tokens; ref may name a repository
// without a project yet (<host>/<owner>/<repo>). GET: Page[DeployToken]; POST TokenCreateRequest:
// DeployToken (with Token).
func projectTokensPath(ref string) string { return projectPath(ref) + "/tokens" }

// namespacePath is one enabled namespace (<host>/<path>). GET: Namespace. DELETE:
// NamespaceDisabled; with deleteProjects, its projects are deleted too.
func namespacePath(ns string, deleteProjects bool) string {
	p := apitypes.NamespacesPath + "/" + escapeSegments(ns)
	if deleteProjects {
		p += "?delete_projects=true"
	}
	return p
}

// membershipPath ends your identities' membership of a namespace. DELETE: MembershipChange.
func membershipPath(ns string) string { return membershipsPath + "/" + escapeSegments(ns) }

// memberPath removes one member identity (<host>/<username>) from a namespace (admins).
// DELETE: MembershipChange.
func memberPath(ns, identity string) string {
	return membershipPath(ns) + "?identity=" + url.QueryEscape(identity)
}

// userPath is one account. PATCH UserPatch: Account; DELETE: 204.
func userPath(id int64) string { return apitypes.UsersPath + "/" + strconv.FormatInt(id, 10) }

// escapeSegments escapes each segment of a slash-separated path such as a namespace, keeping
// the slashes; leading and trailing slashes are dropped.
func escapeSegments(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
