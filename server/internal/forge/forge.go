// Package forge talks to forge APIs on behalf of a logged-in user: identity, namespace admin
// checks and repository permission lookups. It never writes to the forge.
package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/config"
)

// Permission on a repository.
type Permission int

const (
	None Permission = iota
	Read
	Write
	Admin
)

func (p Permission) String() string {
	switch p {
	case None:
		return "none"
	case Read:
		return "read"
	case Write:
		return "write"
	case Admin:
		return "admin"
	}
	return "none"
}

// User is a forge user.
type User struct {
	ID       string
	Username string
}

// Namespace kinds.
const (
	KindUser = apitypes.NamespaceUser // a user's personal namespace
	KindOrg  = apitypes.NamespaceOrg  // an organization or group
)

// Namespace is a forge user or organization/group.
type Namespace struct {
	ID   string
	Path string
	Kind string // KindUser or KindOrg
}

// Repo is a repository with the caller's permission on it.
type Repo struct {
	ID            string
	Path          string
	NamespaceID   string
	NamespacePath string
	Permission    Permission
	// ExplicitRead is evidence that the caller reads the repository through ownership, direct
	// collaboration or inherited team or group access, never through visibility (spec 11.3). Only
	// RepoAccess sets it; an ordinary lookup leaves it false.
	ExplicitRead bool
}

// ErrNotFound means the forge returned 404 (or the caller can't see the object).
var ErrNotFound = errors.New("not found on the forge")

// ErrUnauthorized means the stored forge token is invalid or expired.
var ErrUnauthorized = errors.New("forge rejected the stored token; log in again")

// ErrEvidenceIncomplete means looking for access evidence stopped at maxEvidencePages without an
// answer. It is an error, not a denial: the user may still have access.
var ErrEvidenceIncomplete = errors.New("access evidence spans more pages than are read")

// Forge is one configured forge.
type Forge interface {
	Host() string
	Type() string
	Config() config.Forge
	// OAuthConfig returns the OAuth client config. Endpoint.DeviceAuthURL is set when device flow is used.
	OAuthConfig(redirectURL string) *oauth2.Config
	DeviceFlow() bool
	// DisplayName is the forge's product name as people know it, such as "GitHub".
	DisplayName() string
	// Links builds the URLs of the forge's web pages.
	Links() Links
	// SwitchAccountOptions make the authorize page let the user pick another account, if it can.
	SwitchAccountOptions() []oauth2.AuthCodeOption

	CurrentUser(ctx context.Context, token string) (User, error)
	PersonalNamespace(ctx context.Context, token string, u User) (Namespace, error)
	Namespace(ctx context.Context, token, path string) (Namespace, error)
	// NamespaceByID looks up a namespace by immutable ID. token may be empty (anonymous).
	NamespaceByID(ctx context.Context, token, id string) (Namespace, error)
	IsNamespaceAdmin(ctx context.Context, token string, u User, ns Namespace) (bool, error)
	RepoByPath(ctx context.Context, token, path string) (Repo, error)
	RepoByID(ctx context.Context, token, id string) (Repo, error)
	// RepoAccess is RepoByID for a viewer: it also establishes ExplicitRead for user u, the owner of
	// token, asking the forge for more only when the permission alone isn't evidence. ErrNotFound
	// means the user can't see the repository, ErrUnauthorized that the token is no longer valid.
	RepoAccess(ctx context.Context, token string, u User, id string) (Repo, error)
}

// maxEvidencePages bounds the pages of a paginated list read while looking for access evidence.
const maxEvidencePages = 10

// anyEvidence runs evidence checks in order until one finds access. An error ends the search, except
// ErrEvidenceIncomplete, which is returned only if no later check finds access.
func anyEvidence(checks ...func() (bool, error)) (bool, error) {
	var incomplete error
	for _, check := range checks {
		ok, err := check()
		switch {
		case errors.Is(err, ErrEvidenceIncomplete):
			incomplete = err
		case err != nil:
			return false, err
		case ok:
			return true, nil
		}
	}
	return false, incomplete
}

// New creates the client for a forge config.
func New(cfg config.Forge, client *http.Client) Forge {
	b := base{cfg: cfg, client: client}
	switch cfg.Type {
	case config.ForgeGitLab:
		return &gitlab{b}
	case config.ForgeForgejo, config.ForgeGitea:
		return &forgejo{b}
	default: // github, fake
		return &github{b}
	}
}

// Registry holds all configured forges.
type Registry map[string]Forge

// NewRegistry builds clients for every configured forge.
func NewRegistry(cfg *config.Server, client *http.Client) Registry {
	r := Registry{}
	for _, f := range cfg.Forges {
		r[f.Host] = New(f, client)
	}
	return r
}

type base struct {
	cfg    config.Forge
	client *http.Client
}

func (b *base) Host() string           { return b.cfg.Host }
func (b *base) Type() string           { return b.cfg.Type }
func (b *base) Config() config.Forge   { return b.cfg }
func (b *base) DeviceFlow() bool       { return b.cfg.DeviceFlowEnabled() }
func (b *base) api(path string) string { return b.cfg.APIURL + path }

func (b *base) oauthConfig(redirectURL string, ep oauth2.Endpoint, defaultScopes []string) *oauth2.Config {
	scopes := b.cfg.OAuth.Scopes
	if len(scopes) == 0 {
		scopes = defaultScopes
	}
	if !b.DeviceFlow() {
		ep.DeviceAuthURL = ""
	}
	return &oauth2.Config{
		ClientID:     b.cfg.OAuth.ClientID,
		ClientSecret: b.cfg.OAuth.ClientSecret,
		Endpoint:     ep,
		RedirectURL:  redirectURL,
		Scopes:       scopes,
	}
}

// HTTPError exposes the status separately from potentially sensitive response details.
type HTTPError struct {
	StatusCode int
	detail     string
}

func (e *HTTPError) Error() string { return e.detail }

// get performs an authenticated GET and decodes JSON into out.
func (b *base) get(ctx context.Context, token, url string, out any) error {
	resp, err := b.do(ctx, token, url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// exists performs an authenticated GET and reports whether the object exists: true for 2xx, false
// for 404. The response body is ignored.
func (b *base) exists(ctx context.Context, token, url string) (bool, error) {
	resp, err := b.do(ctx, token, url)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return true, nil
}

// do performs an authenticated GET. A 2xx response is returned for the caller to read and close;
// 404 is ErrNotFound, 401 ErrUnauthorized and any other status an *HTTPError.
func (b *base) do(ctx context.Context, token, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", b.cfg.Host, err)
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusUnauthorized:
		return nil, ErrUnauthorized
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return nil, &HTTPError{
		StatusCode: resp.StatusCode,
		detail:     fmt.Sprintf("%s API %s: HTTP %d: %s", b.cfg.Host, strings.TrimPrefix(url, b.cfg.APIURL), resp.StatusCode, strings.TrimSpace(string(body))),
	}
}

// flexID decodes numeric or string IDs.
type flexID string

func (f *flexID) UnmarshalJSON(b []byte) error {
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexID(n.String())
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = flexID(s)
	return nil
}
