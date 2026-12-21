package apitypes

import (
	"slices"
	"time"
)

// MaxPreviewNumber is the largest PR number that fits a preview hostname.
const MaxPreviewNumber int64 = 9_999_999_999

// ValidPreviewNumber checks an explicit PR number. Callers handle omitted bindings separately.
func ValidPreviewNumber(n int64) bool { return n > 0 && n <= MaxPreviewNumber }

// Access modes of an environment (spec 11.1). AccessInherit is only ever configured: it means "no
// override" and follows the parent policy.
const (
	AccessInherit  = "inherit"
	AccessPublic   = "public"
	AccessPrivate  = "private"
	AccessPassword = "password"
)

// Sources of an environment's effective access mode (EnvironmentAccess.Source).
const (
	AccessSourceServer  = "server"  // the server default
	AccessSourceProject = "project" // the project's production policy or preview default
	AccessSourcePreview = "preview" // the pull/merge request's own override
)

// ConfiguredAccessModes are the values AccessUpdate.Mode accepts.
var ConfiguredAccessModes = []string{AccessInherit, AccessPublic, AccessPrivate, AccessPassword}

// ValidAccessMode reports whether mode is a configurable access mode (inherit included).
func ValidAccessMode(mode string) bool { return slices.Contains(ConfiguredAccessModes, mode) }

// AccessUpdate sets one policy: the project's production, its preview default or one PR. Password
// and GeneratePassword are only allowed (and one of them required) with mode password. The server
// generates passwords; GeneratePassword returns the new one once in AccessResult.
type AccessUpdate struct {
	Mode             string `json:"mode"`
	Password         string `json:"password,omitempty"`
	GeneratePassword bool   `json:"generate_password,omitempty"`
}

// EnvironmentAccess is how one environment (or the preview default) is protected. It never
// contains a password or hash.
type EnvironmentAccess struct {
	Configured string `json:"configured"` // AccessInherit, AccessPublic, AccessPrivate or AccessPassword
	Effective  string `json:"effective"`  // AccessPublic, AccessPrivate or AccessPassword
	Source     string `json:"source"`     // AccessSourceServer, AccessSourceProject or AccessSourcePreview
	// Pending marks a PR override set before the PR's first deployment; it expires at
	// PendingExpiresAt unless the PR deploys.
	Pending          bool       `json:"pending,omitempty"`
	PendingExpiresAt *time.Time `json:"pending_expires_at,omitempty"`
	UpdatedAt        *time.Time `json:"updated_at,omitempty"` // of the override; nil for inherit
	Warnings         []string   `json:"warnings,omitempty"`
}

// PreviewAccess is the access of one pull/merge request's preview.
type PreviewAccess struct {
	Number int64 `json:"number"`
	EnvironmentAccess
}

// ProjectAccess is returned by GET ProjectAccessPath.
type ProjectAccess struct {
	Project string `json:"project"`
	// RepoPrivate tells whether the repository is not publicly readable; nil when unknown.
	RepoPrivate *bool             `json:"repo_private,omitempty"`
	Production  EnvironmentAccess `json:"production"`
	Previews    EnvironmentAccess `json:"previews"` // the preview default
	Overrides   []PreviewAccess   `json:"overrides"`
}

// AccessResult is returned by every access update. GeneratedPassword is set only when the server
// generated one, and only in this response.
type AccessResult struct {
	Access            EnvironmentAccess `json:"access"`
	GeneratedPassword string            `json:"generated_password,omitempty"`
}

// ProjectCreateRequest registers a project before its first upload (POST ProjectsPath).
type ProjectCreateRequest struct {
	Repo             string        `json:"repo"` // <forge host>/<owner>/<repo>
	Name             string        `json:"name,omitempty"`
	ProductionBranch string        `json:"production_branch,omitempty"`
	ProductionAccess *AccessUpdate `json:"production_access,omitempty"`
	PreviewAccess    *AccessUpdate `json:"preview_access,omitempty"` // the preview default
}

// ProjectWriteResult is returned by POST ProjectsPath and PATCH ProjectPath: the project, plus the
// passwords the server generated for this request (shown once).
type ProjectWriteResult struct {
	Project
	ProductionPassword string `json:"production_password,omitempty"`
	PreviewPassword    string `json:"preview_password,omitempty"`
}

// Project token scopes (spec 11.5).
const (
	ScopePreviewRead      = "preview:read"
	ScopePreviewDeploy    = "preview:deploy"
	ScopeProductionRead   = "production:read"
	ScopeProductionDeploy = "production:deploy"
)

// TokenScopes lists every scope in display order.
var TokenScopes = []string{ScopePreviewRead, ScopePreviewDeploy, ScopeProductionRead, ScopeProductionDeploy}

// DefaultTokenScopes are the scopes of a token created without any.
var DefaultTokenScopes = []string{ScopePreviewDeploy}
