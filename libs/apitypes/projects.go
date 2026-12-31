// Package apitypes defines the wire contracts of the HTTP API (/api/v1), shared by the server,
// the CLI and the TUI: the request and response bodies of every endpoint, their paths (paths.go)
// and the enum-like string values they carry.
package apitypes

import "github.com/forge-pages/forge-pages/libs/wire"

// Permissions of the caller on a project's repository (Project.Permission).
const (
	PermissionRead  = "read"
	PermissionWrite = "write"
	PermissionAdmin = "admin"
)

// Project is the project response returned by the API. ProductionTLS covers the standard production URL and
// PreviewTLS the project's previews; both are nil when the server manages no certificates (local HTTP).
// Namespace is the forge user or org the repository is in now. NamespaceEnabled is false when it isn't
// enabled (e.g. the repository was transferred), so deploys are rejected. Only GET /projects/{p} fills
// RepoPrivate, which is nil when unknown.
type Project = wire.Project

// Domain is one of a project's custom domains and its verification state. Primary marks the active
// primary domain: the production URL, which the project's other ready domains redirect to (ADR-0010).
// While no domain is active as the primary, it marks the first one in the repo config.
type Domain = wire.Domain

// DomainStatus is returned by GET /projects/{p}/domain and POST /projects/{p}/domain/recheck: the
// project's custom domains in repo config order (on recheck, the domains that were checked).
type DomainStatus = wire.DomainStatus

// DomainRecheckRequest is the optional body of POST /projects/{p}/domain/recheck. An empty Domain
// rechecks all of the project's domains.
type DomainRecheckRequest = wire.DomainRecheckRequest

// ProjectPatch contains the optional fields accepted by PATCH (ProjectWriteResult).
type ProjectPatch = wire.ProjectPatch

// Deployment statuses.
const (
	DeploymentStaging  = "staging" // still uploading; never listed
	DeploymentActive   = "active"
	DeploymentInactive = "inactive"
)

// Deployment is one upload of a project's site to EnvironmentProduction or PreviewEnvironment(n).
type Deployment = wire.Deployment

// ProjectLinks and DeploymentLinks are URLs of pages on the forge. An empty one means that there is
// nothing to link to: show plain text and never guess a URL.
type (
	ProjectLinks    = wire.ProjectLinks
	DeploymentLinks = wire.DeploymentLinks
)

// DeploymentCI is the CI run a deployment came from. Deployments by project token have none.
type DeploymentCI = wire.DeploymentCI

// DeploymentFile is a file or folder of a deployment, as
// GET /projects/{p}/deployments/{id}/files lists it.
type DeploymentFile = wire.DeploymentFile

// RollbackRequest picks the production deployment to reactivate (POST /projects/{p}/rollback);
// zero means the one before the active one.
type RollbackRequest = wire.RollbackRequest

// RollbackResult is the production deployment that's active now.
type RollbackResult = wire.RollbackResult

// Preview is a pull/merge request's preview environment.
type Preview = wire.Preview

// PreviewDeleted is returned by DELETE /projects/{p}/previews/{n}. Project and Environment are empty when
// a CI caller's repository has no project. Fields are in JSON key order, like the map the server
// encodes today.
type PreviewDeleted = wire.PreviewDeleted

// ProjectToken is a repository's project token (spec 11.5). Token is only set in the response that
// created it. Preview restricts every preview operation to one pull/merge request.
type ProjectToken = wire.ProjectToken

// DeployToken is the name project tokens had before the protection release.
//
// Deprecated: use ProjectToken.
type DeployToken = ProjectToken

// TokenCreateRequest creates a project token (POST /projects/{p}/tokens). Without scopes the token gets
// DefaultTokenScopes. The obsolete allow_production field is rejected even when false.
type TokenCreateRequest = wire.TokenCreateRequest
