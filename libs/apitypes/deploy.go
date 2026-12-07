package apitypes

import "github.com/forge-pages/forge-pages/libs/repoconfig"

// Deploy targets.
const (
	DeployTargetAuto       = "auto"
	DeployTargetProduction = "production"
	DeployTargetPreview    = "preview"
)

// DeployRequest is the deploy metadata sent by the CLI.
type DeployRequest struct {
	Target    string          `json:"target"`
	Preview   int             `json:"preview,omitempty"`
	CommitSHA string          `json:"commit_sha,omitempty"`
	Ref       string          `json:"ref,omitempty"`
	Config    repoconfig.Repo `json:"config"`
}

// DeployResult is returned to the CLI.
type DeployResult struct {
	URL          string   `json:"url"`
	Project      string   `json:"project"`
	Environment  string   `json:"environment"`
	DeploymentID int64    `json:"deployment_id"`
	Warnings     []string `json:"warnings,omitempty"`
}
