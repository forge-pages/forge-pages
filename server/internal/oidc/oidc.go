// Package oidc verifies CI identity tokens from every configured forge and normalises their claims (spec 3.2, 8.3).
package oidc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// ClockSkew is the allowed clock difference for exp/nbf/iat.
const ClockSkew = 60 * time.Second

// Identity is the normalised content of a verified CI identity token.
type Identity struct {
	Forge          string `json:"forge"`      // forge host from the server config
	ForgeType      string `json:"forge_type"` // github, gitlab, forgejo, gitea, fake
	Issuer         string `json:"issuer"`
	Subject        string `json:"subject"`
	RepoID         string `json:"repo_id"`
	RepoPath       string `json:"repo_path"`
	NamespaceID    string `json:"namespace_id"`
	NamespacePath  string `json:"namespace_path"`
	Ref            string `json:"ref"` // always a full ref, e.g. refs/heads/main
	SHA            string `json:"sha"`
	PRNumber       int    `json:"pr_number,omitempty"` // from the token; 0 if the token doesn't carry one
	PipelineSource string `json:"pipeline_source,omitempty"`
	EventName      string `json:"event_name,omitempty"`

	// Forge-neutral pull request facts, derived from the forge-specific claims above.

	// PullRequest is set when the run is for a pull/merge request (with or without PRNumber).
	PullRequest bool `json:"pull_request,omitempty"`
	// PRNumberFromRequest is set when the forge's tokens never carry the pull request number, so
	// the deploy request names the preview (GitLab).
	PRNumberFromRequest bool `json:"pr_number_from_request,omitempty"`
	// MergeRequestPipeline is set for runs whose request may name a preview: merge request
	// pipelines (not external pull request pipelines) on forges with PRNumberFromRequest.
	MergeRequestPipeline bool `json:"merge_request_pipeline,omitempty"`
	// ResolveByPath is set when the token has no repository/owner ID claims (Forgejo 15): the IDs
	// must be looked up on the forge by RepoPath before the identity is used.
	ResolveByPath bool `json:"-"`

	// Run describes the CI run. It is informational: nothing is authorized by it, and any part can
	// be missing.
	Run Run `json:"run"`
}

// Run is where a CI identity token comes from. It is stored with the deployment as JSON.
type Run struct {
	Issuer   string `json:"issuer,omitempty"`
	Subject  string `json:"subject,omitempty"`
	Event    string `json:"event,omitempty"`
	ID       string `json:"id,omitempty"`      // unique on the forge; GitLab's pipeline ID
	Number   string `json:"number,omitempty"`  // counts within the repository or workflow; not on GitLab
	Attempt  string `json:"attempt,omitempty"` // not on GitLab
	Workflow string `json:"workflow,omitempty"`
	// WorkflowFile is a path in the deploying repository, empty for a workflow from elsewhere.
	WorkflowFile string `json:"workflow_file,omitempty"`
	WorkflowSHA  string `json:"workflow_sha,omitempty"`
	Actor        string `json:"actor,omitempty"`
}

// Error is a verification failure that is safe to show to the client.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func fail(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

// Verifier verifies tokens from all configured issuers.
type Verifier struct {
	audience string
	maxAge   time.Duration
	client   *http.Client
	now      func() time.Time

	byIssuer map[string]config.Forge

	mu        sync.Mutex
	verifiers map[string]*gooidc.IDTokenVerifier
}

// NewVerifier creates a verifier for all forges with OIDC enabled. client is used for discovery
// and JWKS requests, now is the clock for the token age checks.
func NewVerifier(cfg *config.Server, client *http.Client, now func() time.Time) *Verifier {
	v := &Verifier{
		audience:  cfg.OIDC.Audience,
		maxAge:    cfg.OIDC.MaxTokenAge.D(),
		client:    client,
		now:       now,
		byIssuer:  map[string]config.Forge{},
		verifiers: map[string]*gooidc.IDTokenVerifier{},
	}
	for _, f := range cfg.Forges {
		if f.OIDCEnabled() {
			v.byIssuer[strings.TrimSuffix(f.OIDCIssuer, "/")] = f
		}
	}
	return v
}

// LooksLikeJWT reports whether a bearer token has JWT shape.
func LooksLikeJWT(tok string) bool {
	return strings.Count(tok, ".") == 2 && !strings.ContainsAny(tok, " \t")
}

// Verify checks the token against the checklist in spec 8.3 and returns normalised claims.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Identity, error) {
	iss, err := unverifiedIssuer(raw)
	if err != nil {
		return nil, err
	}
	forge, ok := v.byIssuer[strings.TrimSuffix(iss, "/")]
	if !ok {
		return nil, fail("token issuer %q is not a forge configured on this server", iss)
	}
	verifier, err := v.verifier(ctx, forge)
	if err != nil {
		return nil, err
	}
	tok, err := verifier.Verify(gooidc.ClientContext(ctx, v.client), raw)
	if err != nil {
		var exp *gooidc.TokenExpiredError
		if errors.As(err, &exp) {
			return nil, fail("CI identity token expired at %s", exp.Expiry.UTC().Format(time.RFC3339))
		}
		return nil, fail("CI identity token rejected: %v", err)
	}
	if len(tok.Audience) != 1 || tok.Audience[0] != v.audience {
		return nil, fail("token audience %v must be exactly %q", tok.Audience, v.audience)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return nil, fail("reading token claims: %v", err)
	}
	now := v.now()
	iat, ok := numClaim(claims, "iat")
	if !ok {
		return nil, fail("token has no iat claim")
	}
	issued := time.Unix(iat, 0)
	if issued.After(now.Add(ClockSkew)) {
		return nil, fail("token issued in the future (iat %s)", issued.UTC().Format(time.RFC3339))
	}
	if now.Sub(issued) > v.maxAge+ClockSkew {
		return nil, fail("token is older than %s; request a fresh one in the deploy step", v.maxAge)
	}
	if nbf, ok := numClaim(claims, "nbf"); ok && time.Unix(nbf, 0).After(now.Add(ClockSkew)) {
		return nil, fail("token not valid yet (nbf)")
	}
	id, err := Normalize(forge.Type, claims)
	if err != nil {
		return nil, err
	}
	id.Forge = forge.Host
	id.ForgeType = forge.Type
	id.Issuer = iss
	id.Subject = tok.Subject
	id.Run.Issuer, id.Run.Subject = id.Issuer, id.Subject
	return id, nil
}

func (v *Verifier) verifier(ctx context.Context, f config.Forge) (*gooidc.IDTokenVerifier, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if vf, ok := v.verifiers[f.OIDCIssuer]; ok {
		return vf, nil
	}
	ctx = gooidc.ClientContext(ctx, v.client)
	// JWKS is only fetched from the issuer's own discovery document; the provider checks that the
	// discovery document's issuer matches.
	p, err := gooidc.NewProvider(ctx, f.OIDCIssuer)
	if err != nil {
		return nil, fail("can't reach OIDC discovery for %s: %v", f.OIDCIssuer, err)
	}
	var meta struct {
		Algs []string `json:"id_token_signing_alg_values_supported"`
	}
	_ = p.Claims(&meta)
	algs := filterAlgs(meta.Algs)
	vf := p.VerifierContext(context.WithoutCancel(ctx), &gooidc.Config{
		ClientID:             v.audience,
		SupportedSigningAlgs: algs,
		Now:                  func() time.Time { return v.now().Add(-ClockSkew) }, // exp gets ClockSkew leeway
	})
	v.verifiers[f.OIDCIssuer] = vf
	return vf, nil
}

// filterAlgs keeps only asymmetric algorithms; "none" and HMAC are never accepted.
func filterAlgs(algs []string) []string {
	var out []string
	for _, a := range algs {
		switch a {
		case "RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA":
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		out = []string{"RS256"}
	}
	return out
}

func unverifiedIssuer(raw string) (string, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", fail("malformed token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fail("malformed token payload")
	}
	var c struct {
		Iss string `json:"iss"`
	}
	if err := json.Unmarshal(payload, &c); err != nil || c.Iss == "" {
		return "", fail("token has no issuer")
	}
	return c.Iss, nil
}
