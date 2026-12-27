package fakeforge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func (s *Server) handleDiscovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.Issuer,
		"jwks_uri":                              s.Issuer + "/jwks",
		"authorization_endpoint":                s.web() + "/login/oauth/authorize",
		"token_endpoint":                        s.Issuer + "/login/oauth/access_token",
		"device_authorization_endpoint":         s.Issuer + "/login/device/code",
		"response_types_supported":              []string{"id_token"},
		"subject_types_supported":               []string{"public", "pairwise"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"claims_supported":                      []string{"sub", "aud", "exp", "iat", "iss", "jti", "nbf", "ref", "repository", "repository_id", "repository_owner", "repository_owner_id", "sha"},
	})
}

func (s *Server) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{s.jwk()}})
}

// ShapeClaim names the real forge (github, gitlab or forgejo) whose claim layout a minted token
// follows. The server reads it for tokens from a fake forge instead of guessing from the claims.
const ShapeClaim = "fakeforge_shape"

// MintOptions describes a CI identity token to mint.
type MintOptions struct {
	Repo           string // owner/name; must exist unless RepoID/OwnerID are given
	Ref            string // full ref, e.g. refs/heads/main or refs/pull/3/merge
	Audience       string
	Shape          string // github (default) | gitlab | forgejo; sent as the ShapeClaim claim
	SHA            string
	PipelineSource string // gitlab only
	Age            time.Duration
	TTL            time.Duration
	RepoID         int64
	OwnerID        int64
}

// Mint signs a CI identity token shaped like the given forge's.
func (s *Server) Mint(o MintOptions) (string, error) {
	owner, name, ok := strings.Cut(o.Repo, "/")
	if !ok {
		return "", fmt.Errorf("repo must be owner/name")
	}
	s.mu.Lock()
	if o.RepoID == 0 {
		r, found := s.repo(owner, name)
		if !found {
			s.mu.Unlock()
			return "", fmt.Errorf("unknown repo %q", o.Repo)
		}
		o.RepoID = r.ID
	}
	if o.OwnerID == 0 {
		o.OwnerID, _ = s.ownerID(owner)
	}
	run, actor := s.nextRun, owner
	s.nextRun++
	if org, ok := s.org(owner); ok && len(org.Owners) > 0 {
		actor = org.Owners[0]
	}
	s.mu.Unlock()
	// As on a real instance, the ID of a run differs from its number in the repository.
	runID, runNumber := strconv.FormatInt(1000+run, 10), strconv.FormatInt(run, 10)
	if o.Ref == "" {
		o.Ref = "refs/heads/main"
	}
	if o.Audience == "" {
		o.Audience = "http://localhost:8080"
	}
	if o.SHA == "" {
		o.SHA = strings.Repeat("0", 32) + randHex(4)
	}
	if o.TTL == 0 {
		o.TTL = 5 * time.Minute
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	now = now.Add(-o.Age)
	c := map[string]any{
		"iss": s.Issuer,
		"aud": o.Audience,
		"iat": now.Unix(),
		"nbf": now.Unix(),
		"exp": now.Add(o.TTL).Unix(),
		"jti": randHex(8),
		"sha": o.SHA,
	}
	if o.Shape == "" {
		o.Shape = "github"
	}
	// One issuer mints all three claim layouts, so each token names the forge it imitates.
	c[ShapeClaim] = o.Shape
	repoID, ownerID := strconv.FormatInt(o.RepoID, 10), strconv.FormatInt(o.OwnerID, 10)
	switch o.Shape {
	case "github":
		c["sub"] = "repo:" + o.Repo + ":ref:" + o.Ref
		c["repository"] = o.Repo
		c["repository_id"] = repoID
		c["repository_owner"] = owner
		c["repository_owner_id"] = ownerID
		c["ref"] = o.Ref
		c["event_name"] = "push"
		if strings.HasPrefix(o.Ref, "refs/pull/") {
			c["event_name"] = "pull_request"
		}
		c["actor"] = actor
		c["run_id"], c["run_number"], c["run_attempt"] = runID, runNumber, "1"
		c["workflow"] = "Pages"
		c["workflow_ref"] = o.Repo + "/.github/workflows/pages.yml@" + o.Ref
		c["workflow_sha"] = o.SHA
	case "gitlab":
		ref, refType := strings.TrimPrefix(o.Ref, "refs/heads/"), "branch"
		if strings.HasPrefix(o.Ref, "refs/tags/") {
			ref, refType = strings.TrimPrefix(o.Ref, "refs/tags/"), "tag"
		}
		src := o.PipelineSource
		if src == "" {
			src = "push"
		}
		c["sub"] = "project_path:" + o.Repo + ":ref_type:" + refType + ":ref:" + ref
		c["project_id"] = repoID
		c["project_path"] = o.Repo
		c["namespace_id"] = ownerID
		c["namespace_path"] = owner
		c["ref"] = ref
		c["ref_type"] = refType
		c["ref_path"] = o.Ref
		c["pipeline_source"] = src
		c["pipeline_id"] = runID
		c["user_login"] = actor
		c["ci_config_ref_uri"] = "fakeforge/" + o.Repo + "//.gitlab-ci.yml@" + o.Ref
		c["ci_config_sha"] = o.SHA
	case "forgejo":
		// Forgejo 15 (verified against a real token): GitHub-style claims without any IDs, so the
		// server resolves the repository by path on the forge.
		c["sub"] = fmt.Sprintf("repo:%s:ref:%s", o.Repo, o.Ref)
		c["repository"] = o.Repo
		c["repository_owner"] = owner
		c["ref"] = o.Ref
		c["ref_type"] = "branch"
		c["ref_protected"] = "false"
		c["actor"] = actor
		c["event_name"] = "push"
		if strings.HasPrefix(o.Ref, "refs/pull/") {
			c["event_name"] = "pull_request"
		}
		c["run_id"], c["run_number"], c["run_attempt"] = runID, runNumber, "1"
		c["workflow"] = "pages.yml"
		c["workflow_ref"] = o.Repo + "/.forgejo/workflows/pages.yml@" + o.Ref
	default:
		return "", fmt.Errorf("unknown shape %q", o.Shape)
	}
	return s.Sign(c)
}

// Sign signs arbitrary claims with the forge's key (tests can craft bad tokens).
func (s *Server) Sign(claims map[string]any) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: s.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", s.kid))
	if err != nil {
		return "", err
	}
	return jwt.Signed(signer).Claims(claims).Serialize()
}

func mintOptionsFromQuery(q map[string][]string) MintOptions {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	o := MintOptions{
		Repo: get("repo"), Ref: get("ref"), Audience: get("aud"), Shape: get("shape"),
		SHA: get("sha"), PipelineSource: get("pipeline_source"),
	}
	if o.Audience == "" {
		o.Audience = get("audience")
	}
	if a, err := strconv.Atoi(get("age")); err == nil {
		o.Age = time.Duration(a) * time.Second
	}
	if n, err := strconv.ParseInt(get("repo_id"), 10, 64); err == nil {
		o.RepoID = n
	}
	if n, err := strconv.ParseInt(get("owner_id"), 10, 64); err == nil {
		o.OwnerID = n
	}
	return o
}

// GET /mint?repo=acme/docs&ref=refs/heads/main&aud=…&shape=github → raw JWT.
func (s *Server) handleMint(w http.ResponseWriter, r *http.Request) {
	tok, err := s.Mint(mintOptionsFromQuery(r.URL.Query()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(tok))
}

// GET /actions/token?repo=…&ref=…&audience=… → {"value": jwt}, mimicking ACTIONS_ID_TOKEN_REQUEST_URL.
func (s *Server) handleActionsToken(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		http.Error(w, "missing request token", http.StatusUnauthorized)
		return
	}
	tok, err := s.Mint(mintOptionsFromQuery(r.URL.Query()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"value": tok})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
