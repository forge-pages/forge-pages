package oidc

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

var prRefRe = regexp.MustCompile(`^refs/pull/(\d+)/(merge|head)$`)

// fakeShapeClaim is the claim in which the fake forge (one issuer minting GitHub-, GitLab- and
// Forgejo-shaped tokens) names the real forge a token imitates; see fakeforge.ShapeClaim.
const fakeShapeClaim = "fakeforge_shape"

// claimShape returns the forge type whose claim layout a token follows: the forge's own type, or
// for the fake forge the type its token declares.
func claimShape(forgeType string, c map[string]any) string {
	if forgeType != config.ForgeFake {
		return forgeType
	}
	return str(c, fakeShapeClaim)
}

// Normalize maps forge-specific claims to an Identity (forge host/type/issuer are filled by the
// caller), including the forge-neutral pull request facts the deploy rules use.
func Normalize(forgeType string, c map[string]any) (*Identity, error) {
	forgeType = claimShape(forgeType, c)
	id := &Identity{
		SHA:       str(c, "sha"),
		EventName: str(c, "event_name"),
	}
	switch forgeType {
	case config.ForgeGitHub:
		id.RepoID = str(c, "repository_id")
		id.RepoPath = str(c, "repository")
		id.NamespaceID = str(c, "repository_owner_id")
		id.NamespacePath = str(c, "repository_owner")
		id.Ref = str(c, "ref")
	case config.ForgeGitLab:
		id.RepoID = str(c, "project_id")
		id.RepoPath = str(c, "project_path")
		id.NamespaceID = str(c, "namespace_id")
		id.NamespacePath = str(c, "namespace_path")
		id.PipelineSource = str(c, "pipeline_source")
		ref := str(c, "ref")
		if ref == "" || id.PipelineSource == "" {
			return nil, fail("GitLab token has no ref or pipeline source")
		}
		switch str(c, "ref_type") {
		case "branch":
			id.Ref = "refs/heads/" + ref
		case "tag":
			id.Ref = "refs/tags/" + ref
		default:
			return nil, fail("GitLab token has an invalid ref_type")
		}
		if fullRef := str(c, "ref_path"); fullRef != "" && fullRef != id.Ref {
			return nil, fail("GitLab token has inconsistent ref claims")
		}
		// GitLab tokens never carry the MR number: inside merge request pipelines the deploy
		// request names the preview (spec 9, Q4).
		id.PRNumberFromRequest = true
		switch id.PipelineSource {
		case "merge_request_event":
			id.PullRequest, id.MergeRequestPipeline = true, true
		case "external_pull_request_event":
			id.PullRequest = true
		}
	case config.ForgeForgejo, config.ForgeGitea:
		id.RepoID = str(c, "repository_id")
		id.RepoPath = str(c, "repository")
		id.NamespacePath = str(c, "repository_owner")
		id.NamespaceID = str(c, "repository_owner_id")
		// Forgejo 15 tokens carry no IDs at all (sub is "repo:<owner>/<repo>:ref:<ref>"). Never derive
		// IDs from names: the caller resolves the repository by path on the forge instead.
		id.ResolveByPath = id.RepoID == "" || id.NamespaceID == ""
		if id.NamespacePath == "" {
			id.NamespacePath, _, _ = strings.Cut(id.RepoPath, "/")
		}
		id.Ref = str(c, "ref")
	default:
		return nil, fail("unsupported forge type %q", forgeType)
	}
	if forgeType != config.ForgeGitLab {
		if m := prRefRe.FindStringSubmatch(id.Ref); m != nil {
			id.PRNumber, _ = strconv.Atoi(m[1])
		}
		id.PullRequest = id.PRNumber > 0 || id.EventName == "pull_request" || id.EventName == "pull_request_target"
	}
	switch {
	case id.RepoPath == "" || (id.RepoID == "" && !id.ResolveByPath):
		return nil, fail("token has no repository claims")
	case id.NamespaceID == "" && forgeType != config.ForgeGitLab && !id.ResolveByPath:
		return nil, fail("token has no repository owner ID claim")
	case id.NamespacePath == "" && forgeType == config.ForgeGitLab:
		return nil, fail("token has no namespace_path claim")
	case id.Ref == "":
		return nil, fail("token has no ref claim")
	}
	id.Run = runOf(forgeType, c, id)
	return id, nil
}

// runOf reads what the claims tell about the CI run. Missing claims are left empty.
func runOf(forgeType string, c map[string]any, id *Identity) Run {
	if forgeType == config.ForgeGitLab {
		// "gitlab.example.com/group/project//.gitlab-ci.yml@refs/heads/main", or null for a
		// configuration outside the project.
		r := Run{
			Event: id.PipelineSource, ID: str(c, "pipeline_id"), Actor: str(c, "user_login"),
			WorkflowSHA: str(c, "ci_config_sha"),
		}
		where, file, _ := strings.Cut(refPath(str(c, "ci_config_ref_uri")), "//")
		if hasSuffixFold(where, "/"+id.RepoPath) {
			r.WorkflowFile, r.Workflow = file, file
		}
		return r
	}
	r := Run{
		Event: id.EventName, ID: str(c, "run_id"), Number: str(c, "run_number"), Attempt: str(c, "run_attempt"),
		Workflow: str(c, "workflow"), WorkflowSHA: str(c, "workflow_sha"), Actor: str(c, "actor"),
	}
	// "octo-org/octo-repo/.github/workflows/pages.yml@refs/heads/main"
	where, prefix := refPath(str(c, "workflow_ref")), id.RepoPath+"/"
	if len(where) > len(prefix) && strings.EqualFold(where[:len(prefix)], prefix) {
		r.WorkflowFile = where[len(prefix):]
	}
	r.Workflow = cmp.Or(r.Workflow, r.WorkflowFile)
	return r
}

// refPath is the part of "<path>@<ref>" before the ref.
func refPath(s string) string {
	s, _, _ = strings.Cut(s, "@refs/")
	return s
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func str(c map[string]any, k string) string {
	switch v := c[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case json.Number:
		return v.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func numClaim(c map[string]any, k string) (int64, bool) {
	switch v := c[k].(type) {
	case float64:
		return int64(v), true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// MatchesGitLabNamespace reports whether a token's namespace_path is covered by an enabled group path.
func MatchesGitLabNamespace(tokenPath, enabledPath string) bool {
	t, e := strings.ToLower(tokenPath), strings.ToLower(enabledPath)
	return t == e || strings.HasPrefix(t, e+"/")
}
