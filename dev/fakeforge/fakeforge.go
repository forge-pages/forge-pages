// Package fakeforge is a small in-memory forge for local development and tests.
// It is an OIDC issuer for CI identity tokens, an OAuth server (authorization code + PKCE and
// device flow), and serves a GitHub-compatible subset of the REST API under /api/v3.
package fakeforge

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	_ "embed" // seed.yml
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"gopkg.in/yaml.v3"
)

// User is a forge user.
type User struct {
	ID    int64  `yaml:"id" json:"id"`
	Login string `yaml:"login" json:"login"`
}

// Org is a forge organization.
type Org struct {
	ID      int64    `yaml:"id"`
	Login   string   `yaml:"login"`
	Owners  []string `yaml:"owners"`
	Members []string `yaml:"members"`
}

// Repo is a repository. Permissions maps user login → read|write|admin.
type Repo struct {
	ID          int64             `yaml:"id"`
	Owner       string            `yaml:"owner"`
	Name        string            `yaml:"name"`
	Private     bool              `yaml:"private"`
	Permissions map[string]string `yaml:"permissions"`
}

// State is the seed data (seed.yml in this package is the default).
type State struct {
	Users []User `yaml:"users"`
	Orgs  []Org  `yaml:"orgs"`
	Repos []Repo `yaml:"repos"`
}

//go:embed seed.yml
var defaultSeed []byte

// DefaultState is the embedded seed.yml, used when no config file is given.
func DefaultState() State {
	s, err := parseState(defaultSeed)
	if err != nil {
		panic("fakeforge: embedded seed.yml: " + err.Error())
	}
	return s
}

// LoadState reads a YAML seed file.
func LoadState(path string) (State, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	s, err := parseState(raw)
	if err != nil {
		return State{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func parseState(raw []byte) (State, error) {
	var s State
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return State{}, err
	}
	return s, nil
}

// Comment is an issue/PR comment.
type Comment struct {
	ID        int64     `json:"id"`
	Repo      string    `json:"-"`
	Number    int       `json:"-"`
	Body      string    `json:"body"`
	User      User      `json:"user"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type authCode struct {
	user          string
	challenge     string
	redirectURI   string
	clientID      string
	expiresAt     time.Time
	challengeMeth string
}

type deviceCode struct {
	userCode  string
	user      string // set when approved
	denied    bool
	expiresAt time.Time
}

type pendingAuth struct {
	clientID, redirectURI, state, challenge, method string
}

// Server is a running fake forge.
type Server struct {
	// Issuer is the base URL servers use: the OIDC issuer, and where the JWKS is fetched.
	Issuer string
	// WebURL is the base URL browsers use for login pages. Empty means Issuer. It differs when
	// the server reaches the fake forge by a container name the browser can't resolve.
	WebURL string
	// AutoApprove, if set, approves browser logins as this user without showing a page.
	AutoApprove string
	// DeviceInterval is the polling interval returned for device codes.
	DeviceInterval int
	// Now is the clock for minted CI tokens (tests move it together with the server's clock).
	Now func() time.Time

	key *rsa.PrivateKey
	kid string

	mu          sync.Mutex
	state       State
	tokens      map[string]string // access token → login
	refresh     map[string]string // refresh token → login
	codes       map[string]*authCode
	devices     map[string]*deviceCode // device code → state
	pending     map[string]*pendingAuth
	comments    []*Comment
	nextComment int64
	nextRun     int64
	mux         *http.ServeMux
}

// web returns the browser-facing base URL.
func (s *Server) web() string {
	if s.WebURL != "" {
		return strings.TrimSuffix(s.WebURL, "/")
	}
	return s.Issuer
}

// New creates a fake forge with the given issuer URL and state.
func New(issuer string, st State) (*Server, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	s := &Server{
		Issuer:         strings.TrimSuffix(issuer, "/"),
		DeviceInterval: 1,
		key:            key,
		kid:            randHex(8),
		state:          st,
		tokens:         map[string]string{},
		refresh:        map[string]string{},
		codes:          map[string]*authCode{},
		devices:        map[string]*deviceCode{},
		pending:        map[string]*pendingAuth{},
		nextComment:    1,
		nextRun:        1,
	}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) routes() {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	m.HandleFunc("GET /", s.handleIndex)
	// OIDC
	m.HandleFunc("GET /.well-known/openid-configuration", s.handleDiscovery)
	m.HandleFunc("GET /jwks", s.handleJWKS)
	m.HandleFunc("GET /mint", s.handleMint)
	m.HandleFunc("GET /actions/token", s.handleActionsToken)
	// OAuth
	m.HandleFunc("GET /login/oauth/authorize", s.handleAuthorize)
	m.HandleFunc("GET /login/oauth/approve", s.handleApprove)
	m.HandleFunc("POST /login/oauth/access_token", s.handleToken)
	m.HandleFunc("POST /login/device/code", s.handleDeviceCode)
	m.HandleFunc("GET /login/device", s.handleDevicePage)
	m.HandleFunc("POST /login/device", s.handleDeviceApprove)
	// API
	m.HandleFunc("GET /api/v3/user", s.api(s.apiUser))
	m.HandleFunc("GET /api/v3/users/{name}", s.api(s.apiUsers))
	m.HandleFunc("GET /api/v3/orgs/{org}", s.api(s.apiOrg))
	m.HandleFunc("GET /api/v3/user/memberships/orgs/{org}", s.api(s.apiMembership))
	m.HandleFunc("GET /api/v3/repos/{owner}/{repo}", s.api(s.apiRepo))
	m.HandleFunc("GET /api/v3/repositories/{id}", s.api(s.apiRepoByID))
	m.HandleFunc("GET /api/v3/user/repos", s.api(s.apiUserRepos))
	m.HandleFunc("GET /api/v3/user/teams", s.api(s.apiUserTeams))
	m.HandleFunc("GET /api/v3/repos/{owner}/{repo}/issues/{n}/comments", s.api(s.apiListComments))
	m.HandleFunc("POST /api/v3/repos/{owner}/{repo}/issues/{n}/comments", s.api(s.apiCreateComment))
	m.HandleFunc("PATCH /api/v3/repos/{owner}/{repo}/issues/comments/{id}", s.api(s.apiUpdateComment))
	m.HandleFunc("GET /comments", s.handleComments)
	s.mux = m
}

// SetState replaces the seed data (tests).
func (s *Server) SetState(st State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = st
}

// UpdateState mutates the seed data under the lock (tests).
func (s *Server) UpdateState(fn func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
}

// Comments returns a copy of all comments on a repo's issue/PR.
func (s *Server) Comments(repo string, number int) []Comment {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Comment
	for _, c := range s.comments {
		if strings.EqualFold(c.Repo, repo) && c.Number == number {
			out = append(out, *c)
		}
	}
	return out
}

// RevokeTokens invalidates every access and refresh token of a user, as if they revoked the OAuth
// app (tests).
func (s *Server) RevokeTokens(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for t, l := range s.tokens {
		if strings.EqualFold(l, login) {
			delete(s.tokens, t)
		}
	}
	for t, l := range s.refresh {
		if strings.EqualFold(l, login) {
			delete(s.refresh, t)
		}
	}
}

// IssueToken returns an access token for a user, as if they had logged in (tests).
func (s *Server) IssueToken(login string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := "ffa_" + login + "_" + randHex(8)
	s.tokens[tok] = login
	return tok
}

// ApproveDevice approves a pending device code by its user code (tests).
func (s *Server) ApproveDevice(userCode, login string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.userCode == userCode {
			d.user = login
			return nil
		}
	}
	return fmt.Errorf("unknown user code %q", userCode)
}

func (s *Server) user(login string) (User, bool) {
	for _, u := range s.state.Users {
		if strings.EqualFold(u.Login, login) {
			return u, true
		}
	}
	return User{}, false
}

func (s *Server) org(login string) (Org, bool) {
	for _, o := range s.state.Orgs {
		if strings.EqualFold(o.Login, login) {
			return o, true
		}
	}
	return Org{}, false
}

func (s *Server) repo(owner, name string) (Repo, bool) {
	for _, r := range s.state.Repos {
		if strings.EqualFold(r.Owner, owner) && strings.EqualFold(r.Name, name) {
			return r, true
		}
	}
	return Repo{}, false
}

// ownerID returns the user or org ID owning a repo.
func (s *Server) ownerID(owner string) (int64, bool) {
	if o, ok := s.org(owner); ok {
		return o.ID, true
	}
	if u, ok := s.user(owner); ok {
		return u.ID, true
	}
	return 0, false
}

// permission returns none|read|write|admin for a user on a repo.
func (s *Server) permission(r Repo, login string) string {
	if login != "" {
		if strings.EqualFold(r.Owner, login) {
			return "admin"
		}
		if o, ok := s.org(r.Owner); ok {
			for _, ow := range o.Owners {
				if strings.EqualFold(ow, login) {
					return "admin"
				}
			}
		}
		for u, p := range r.Permissions {
			if strings.EqualFold(u, login) {
				return p
			}
		}
	}
	if !r.Private {
		return "read"
	}
	return "none"
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) jwk() jose.JSONWebKey {
	return jose.JSONWebKey{Key: &s.key.PublicKey, KeyID: s.kid, Algorithm: "RS256", Use: "sig"}
}

// sortedDeviceCodes returns the device codes in a stable order for the approvals page.
func sortedDeviceCodes(m map[string]*deviceCode) []string {
	return slices.Sorted(maps.Keys(m))
}
