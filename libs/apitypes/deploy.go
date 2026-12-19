package apitypes

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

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
	URL          string `json:"url"`
	Project      string `json:"project"`
	Environment  string `json:"environment"`
	DeploymentID int64  `json:"deployment_id"`
	// Preview is the pull/merge request number of a preview deploy, 0 for production.
	Preview int `json:"preview,omitempty"`
	// Access is the environment's effective access mode (AccessPublic, AccessPrivate or
	// AccessPassword), for CI comments.
	Access   string   `json:"access,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// DeployStreamType is the media type of a deploy's progress stream, one DeployEvent per line. A
// client asks for it in the Accept header. The server streams only when the deploy has to wait for
// TLS, and answers with a plain DeployResult or ErrorResponse otherwise (spec 6.4).
const DeployStreamType = "application/x-ndjson"

// Stages of a deploy that waits (DeployProgress.Stage).
const (
	DeployStageDNS         = "dns"         // creating the preview's DNS records
	DeployStageCertificate = "certificate" // waiting for the certificate
	DeployStageActivating  = "activating"  // publishing the upload
)

// DeployProgress is a step of a deploy that waits. The server repeats the current one regularly.
type DeployProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

// DeployEvent is one line of a progress stream. Exactly one field is set. The last line has the
// result or the error: a stream that ends without either was interrupted.
type DeployEvent struct {
	Progress *DeployProgress `json:"progress,omitempty"`
	Result   *DeployResult   `json:"result,omitempty"`
	Error    *apierr.Error   `json:"error,omitempty"`
}

// EnvironmentProduction is the environment name of a project's production.
const EnvironmentProduction = "production"

// previewEnvironmentPrefix starts the environment name of a preview, "pr-<n>".
const previewEnvironmentPrefix = "pr-"

// PreviewEnvironment is the environment name of pull/merge request n's preview.
func PreviewEnvironment[N int | int64](n N) string {
	return fmt.Sprintf("%s%d", previewEnvironmentPrefix, n)
}

// ParsePreviewEnvironment returns the pull/merge request number of a preview environment name
// ("pr-42"), or false for anything else.
func ParsePreviewEnvironment(env string) (int, bool) {
	s, ok := strings.CutPrefix(env, previewEnvironmentPrefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}
