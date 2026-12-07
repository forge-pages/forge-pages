// Package apitypes defines the wire contracts of the HTTP API (/api/v1), shared by the server,
// the CLI and the TUI: the request and response bodies of every endpoint, their paths (paths.go)
// and the enum-like string values they carry.
package apitypes

import "time"

// Permissions of the caller on a project's repository (Project.Permission).
const (
	PermissionRead  = "read"
	PermissionWrite = "write"
	PermissionAdmin = "admin"
)

// Project is the project response returned by the API.
type Project struct {
	Name             string  `json:"name"`
	Forge            string  `json:"forge"`
	Repo             string  `json:"repo"`
	RepoID           string  `json:"repo_id"`
	ProductionBranch string  `json:"production_branch"`
	URL              string  `json:"url"`
	ActiveDeployment *int64  `json:"active_deployment,omitempty"`
	Previews         int     `json:"previews"`
	Domain           *Domain `json:"domain,omitempty"`
	Permission       string  `json:"permission,omitempty"` // PermissionRead | PermissionWrite | PermissionAdmin
	// Namespace is the forge user or org the repo is in now; NamespaceEnabled is false when it
	// isn't enabled (e.g. the repo was transferred), so deploys are rejected.
	Namespace        string    `json:"namespace"`
	NamespaceEnabled bool      `json:"namespace_enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RepoRef is the project's repository as <host>/<owner>/<repo>.
func (p Project) RepoRef() string { return p.Forge + "/" + p.Repo }

// CanWrite reports whether the caller may deploy-manage the project (previews, rollbacks).
func (p Project) CanWrite() bool {
	return p.Permission == PermissionWrite || p.Permission == PermissionAdmin
}

// IsAdmin reports whether the caller administers the project's repository.
func (p Project) IsAdmin() bool { return p.Permission == PermissionAdmin }

// Domain is a project's custom domain and its verification state.
type Domain struct {
	Domain       string     `json:"domain"`
	Verified     bool       `json:"verified"`
	LastError    string     `json:"last_error,omitempty"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	CNAMETarget  string     `json:"cname_target"`
	TXTRecord    string     `json:"txt_record"`
	TXTValue     string     `json:"txt_value"`
}

// DomainStatus is returned by GET ProjectDomainPath and POST ProjectDomainRecheckPath. Domain is
// null when the project has no custom domain. Fields are in JSON key order, like the maps the
// server encodes today. (Today the server sends "checked_at": null for a domain that was never
// checked, and leaves it out on recheck; here both are left out.)
type DomainStatus struct {
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Domain    *Domain    `json:"domain"`
	Project   string     `json:"project"`
}

// ProjectPatch contains the optional fields accepted by PATCH.
type ProjectPatch struct {
	ProductionBranch *string `json:"production_branch,omitempty"`
}

// Deployment statuses.
const (
	DeploymentStaging  = "staging" // still uploading; never listed
	DeploymentActive   = "active"
	DeploymentInactive = "inactive"
)

// Deployment is one upload of a project's site.
type Deployment struct {
	ID          int64     `json:"id"`
	Environment string    `json:"environment"` // EnvironmentProduction or PreviewEnvironment(n)
	Status      string    `json:"status"`      // DeploymentActive | DeploymentInactive
	CommitSHA   string    `json:"commit_sha,omitempty"`
	Ref         string    `json:"ref,omitempty"`
	Files       int64     `json:"files"`
	Bytes       int64     `json:"bytes"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// RollbackRequest picks the production deployment to reactivate (POST ProjectRollbackPath);
// zero means the one before the active one.
type RollbackRequest struct {
	DeploymentID int64 `json:"deployment_id,omitempty"`
}

// RollbackResult is the production deployment that's active now. Fields are in JSON key order,
// like the map the server encodes today.
type RollbackResult struct {
	Deployment Deployment `json:"deployment"`
	Project    string     `json:"project"`
	URL        string     `json:"url"`
}

// Preview is a pull/merge request's preview environment.
type Preview struct {
	Number       int64     `json:"number"`
	URL          string    `json:"url"`
	DeploymentID *int64    `json:"deployment_id,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// PreviewDeleted is returned by DELETE ProjectPreviewPath. Project and Environment are empty when
// a CI caller's repository has no project. Fields are in JSON key order, like the map the server
// encodes today.
type PreviewDeleted struct {
	Deleted     bool   `json:"deleted"`
	Environment string `json:"environment,omitempty"`
	Project     string `json:"project,omitempty"`
}

// DeployToken is a repository's deploy token. Token is only set in the response that created it.
type DeployToken struct {
	ID              int64      `json:"id"`
	Repo            string     `json:"repo"` // <host>/<owner>/<repo>
	Description     string     `json:"description,omitempty"`
	AllowProduction bool       `json:"allow_production"`
	CreatedBy       int64      `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	Token           string     `json:"token,omitempty"`
}

// TokenCreateRequest creates a deploy token (POST ProjectTokensPath).
type TokenCreateRequest struct {
	AllowProduction bool   `json:"allow_production"`
	Expires         string `json:"expires"` // a duration such as "90d", or "never"; empty: never
	Description     string `json:"description"`
}
