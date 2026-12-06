// Package apitypes defines wire contracts shared by the API, CLI and TUI.
package apitypes

import (
	"net/url"
	"time"
)

// ProjectsPath is the project collection endpoint.
const ProjectsPath = "/api/v1/projects"

// ProjectPath escapes a project name or a forge/repository reference as one segment.
func ProjectPath(ref string) string { return ProjectsPath + "/" + url.PathEscape(ref) }

// Project is the project response returned by the API.
type Project struct {
	Name             string    `json:"name"`
	Forge            string    `json:"forge"`
	Repo             string    `json:"repo"`
	RepoID           string    `json:"repo_id"`
	ProductionBranch string    `json:"production_branch"`
	URL              string    `json:"url"`
	ActiveDeployment *int64    `json:"active_deployment,omitempty"`
	Previews         int       `json:"previews"`
	Domain           *Domain   `json:"domain,omitempty"`
	Permission       string    `json:"permission,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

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

// ProjectPatch contains the optional fields accepted by PATCH.
type ProjectPatch struct {
	ProductionBranch *string `json:"production_branch,omitempty"`
}
