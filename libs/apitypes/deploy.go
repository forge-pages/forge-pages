package apitypes

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/wire"
)

// Deploy targets.
const (
	DeployTargetAuto       = "auto"
	DeployTargetProduction = "production"
	DeployTargetPreview    = "preview"
)

// DeployRequest is the deploy metadata sent by the CLI.
type DeployRequest = wire.DeployRequest

// DeployResult is returned to the CLI.
type DeployResult = wire.DeployResult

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
type DeployProgress = wire.DeployProgress

// DeployEvent is one line of a progress stream. Exactly one field is set. The last line has the
// result or the error: a stream that ends without either was interrupted.
type DeployEvent = wire.DeployEvent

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
