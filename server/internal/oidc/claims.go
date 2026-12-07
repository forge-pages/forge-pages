package oidc

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

var prRefRe = regexp.MustCompile(`^refs/pull/(\d+)/(merge|head)$`)

// claimShape returns the forge type whose claim layout a token follows: the forge's own type, or
// for the fake forge (which mints GitHub-, GitLab- and Forgejo-shaped tokens from one issuer) the
// real forge its claims imitate.
func claimShape(forgeType string, c map[string]any) string {
	if forgeType != config.ForgeFake {
		return forgeType
	}
	switch {
	case has(c, "project_id"):
		return config.ForgeGitLab
	case has(c, "repository_owner_id"):
		return config.ForgeGitHub
	default:
		return config.ForgeForgejo
	}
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
	return id, nil
}

func has(c map[string]any, k string) bool { _, ok := c[k]; return ok }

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
