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
	Name             string   `json:"name"`
	Forge            string   `json:"forge"`
	Repo             string   `json:"repo"`
	RepoID           string   `json:"repo_id"`
	ProductionBranch string   `json:"production_branch"`
	URL              string   `json:"url"`
	ActiveDeployment *int64   `json:"active_deployment,omitempty"`
	Previews         int      `json:"previews"`
	Domains          []Domain `json:"domains,omitempty"`
	Permission       string   `json:"permission,omitempty"` // PermissionRead | PermissionWrite | PermissionAdmin
	// ProductionTLS covers the standard production URL and PreviewTLS the project's previews.
	// Both are nil when the server manages no certificates (local HTTP).
	ProductionTLS *TLSStatus `json:"production_tls,omitempty"`
	PreviewTLS    *TLSStatus `json:"preview_tls,omitempty"`
	// Namespace is the forge user or org the repo is in now; NamespaceEnabled is false when it
	// isn't enabled (e.g. the repo was transferred), so deploys are rejected.
	Namespace        string `json:"namespace"`
	NamespaceEnabled bool   `json:"namespace_enabled"`
	// ProductionAccess and PreviewAccess (the preview default) are how the project is protected.
	ProductionAccess *EnvironmentAccess `json:"production_access,omitempty"`
	PreviewAccess    *EnvironmentAccess `json:"preview_access,omitempty"`
	// RepoPrivate tells whether the repository isn't publicly readable. Only GET ProjectPath fills
	// it; nil when unknown.
	RepoPrivate *bool     `json:"repo_private,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RepoRef is the project's repository as <host>/<owner>/<repo>.
func (p Project) RepoRef() string { return p.Forge + "/" + p.Repo }

// CanWrite reports whether the caller may deploy-manage the project (previews, rollbacks).
func (p Project) CanWrite() bool {
	return p.Permission == PermissionWrite || p.Permission == PermissionAdmin
}

// IsAdmin reports whether the caller administers the project's repository.
func (p Project) IsAdmin() bool { return p.Permission == PermissionAdmin }

// Domain is one of a project's custom domains and its verification state. Primary marks the active
// primary domain: the production URL, which the project's other ready domains redirect to (ADR-0010).
// While no domain is active as the primary, it marks the first one in the repo config.
type Domain struct {
	Domain    string     `json:"domain"`
	Primary   bool       `json:"primary"`
	Verified  bool       `json:"verified"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	// NeedsTXT and NeedsRouting tell which DNS records the last check found missing or wrong
	// (both before the first check). Neither is set when the domain fails for another reason, e.g.
	// it is verified by another project.
	NeedsTXT     bool       `json:"needs_txt"`
	NeedsRouting bool       `json:"needs_routing"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	CNAMETarget  string     `json:"cname_target"`
	TXTRecord    string     `json:"txt_record"`
	TXTValue     string     `json:"txt_value"`
	// TLS is the domain's certificate, independent of its DNS verification. Nil when the server
	// manages no certificates (local HTTP).
	TLS *TLSStatus `json:"tls,omitempty"`
}

// DomainStatus is returned by GET ProjectDomainPath and POST ProjectDomainRecheckPath: the
// project's custom domains in repo config order (on recheck, the domains that were checked).
type DomainStatus struct {
	Domains []Domain `json:"domains"`
	Project string   `json:"project"`
	// ServerAddresses are the IPs that A/AAAA records of a custom domain must point at. Empty
	// when the server can't tell (see RoutingStep).
	ServerAddresses []string `json:"server_addresses,omitempty"`
}

// DomainRecheckRequest is the optional body of POST ProjectDomainRecheckPath. An empty Domain
// rechecks all of the project's domains.
type DomainRecheckRequest struct {
	Domain string `json:"domain,omitempty"`
}

// ProjectPatch contains the optional fields accepted by PATCH (ProjectWriteResult).
type ProjectPatch struct {
	ProductionBranch *string       `json:"production_branch,omitempty"`
	ProductionAccess *AccessUpdate `json:"production_access,omitempty"`
	PreviewAccess    *AccessUpdate `json:"preview_access,omitempty"` // the preview default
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
	// Access is how the preview is protected.
	Access *EnvironmentAccess `json:"access,omitempty"`
}

// PreviewDeleted is returned by DELETE ProjectPreviewPath. Project and Environment are empty when
// a CI caller's repository has no project. Fields are in JSON key order, like the map the server
// encodes today.
type PreviewDeleted struct {
	Deleted     bool   `json:"deleted"`
	Environment string `json:"environment,omitempty"`
	Project     string `json:"project,omitempty"`
}

// ProjectToken is a repository's project token (spec 11.5). Token is only set in the response that
// created it.
type ProjectToken struct {
	ID          int64    `json:"id"`
	Repo        string   `json:"repo"` // <host>/<owner>/<repo>
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes"` // ScopePreviewRead, ScopePreviewDeploy, ScopeProductionRead, ScopeProductionDeploy
	// Preview restricts every preview operation to one pull/merge request.
	Preview    *int64     `json:"preview,omitempty"`
	CreatedBy  int64      `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	Token      string     `json:"token,omitempty"`
}

// DeployToken is the name project tokens had before the protection release.
//
// Deprecated: use ProjectToken.
type DeployToken = ProjectToken

// TokenCreateRequest creates a project token (POST ProjectTokensPath). Without scopes the token gets
// DefaultTokenScopes. The obsolete allow_production field is rejected even when false.
type TokenCreateRequest struct {
	Scopes      []string `json:"scopes,omitempty"`
	Preview     int64    `json:"preview,omitempty"` // a positive PR number, or 0 for none
	Expires     string   `json:"expires"`           // a duration such as "90d", or "never"; empty: never
	Description string   `json:"description"`
}
