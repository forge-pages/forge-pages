package forge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// github implements GitHub.com, GitHub Enterprise Server and the fake forge (which mimics GHES).
type github struct{ base }

func (g *github) web() string {
	if g.cfg.Host == "github.com" {
		return "https://github.com"
	}
	return g.cfg.URL
}

func (g *github) OAuthConfig(redirectURL string) *oauth2.Config {
	w := g.web()
	return g.oauthConfig(redirectURL, oauth2.Endpoint{
		AuthURL:       w + "/login/oauth/authorize",
		TokenURL:      w + "/login/oauth/access_token",
		DeviceAuthURL: w + "/login/device/code",
		AuthStyle:     oauth2.AuthStyleInParams,
	}, []string{"read:org", "repo"})
}

type ghAccount struct {
	ID    flexID `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

func (g *github) CurrentUser(ctx context.Context, token string) (User, error) {
	var u ghAccount
	if err := g.get(ctx, token, g.api("/user"), &u); err != nil {
		return User{}, err
	}
	return User{ID: string(u.ID), Username: u.Login}, nil
}

func (g *github) PersonalNamespace(_ context.Context, _ string, u User) (Namespace, error) {
	return Namespace{ID: u.ID, Path: u.Username, Kind: KindUser}, nil
}

func (g *github) Namespace(ctx context.Context, token, path string) (Namespace, error) {
	var a ghAccount
	if err := g.get(ctx, token, g.api("/users/"+url.PathEscape(path)), &a); err != nil {
		return Namespace{}, err
	}
	kind := KindUser
	if a.Type == "Organization" {
		kind = KindOrg
	}
	return Namespace{ID: string(a.ID), Path: a.Login, Kind: kind}, nil
}

func (g *github) NamespaceByID(ctx context.Context, token, id string) (Namespace, error) {
	var a ghAccount
	if err := g.get(ctx, token, g.api("/user/"+url.PathEscape(id)), &a); err != nil {
		return Namespace{}, err
	}
	kind := KindUser
	if a.Type == "Organization" {
		kind = KindOrg
	}
	return Namespace{ID: string(a.ID), Path: a.Login, Kind: kind}, nil
}

func (g *github) IsNamespaceAdmin(ctx context.Context, token string, u User, ns Namespace) (bool, error) {
	if ns.Kind == KindUser {
		return ns.ID == u.ID, nil
	}
	var m struct {
		State string `json:"state"`
		Role  string `json:"role"`
	}
	err := g.get(ctx, token, g.api("/user/memberships/orgs/"+url.PathEscape(ns.Path)), &m)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return m.State == "active" && m.Role == "admin", nil
}

type ghRepo struct {
	ID          flexID    `json:"id"`
	Name        string    `json:"name"`
	FullName    string    `json:"full_name"`
	Private     bool      `json:"private"`
	Visibility  string    `json:"visibility"` // public | private | internal (GHES, GHEC)
	Owner       ghAccount `json:"owner"`
	Permissions struct {
		Admin    bool `json:"admin"`
		Maintain bool `json:"maintain"`
		Push     bool `json:"push"`
		Triage   bool `json:"triage"`
		Pull     bool `json:"pull"`
	} `json:"permissions"`
}

// visibleToNonMembers reports whether pull access can come from visibility alone: public
// repositories, and internal ones every enterprise member reads.
func (r ghRepo) visibleToNonMembers() bool {
	if r.Visibility != "" {
		return r.Visibility != "private"
	}
	return !r.Private
}

func (r ghRepo) repo() Repo {
	p := None
	switch {
	case r.Permissions.Admin:
		p = Admin
	case r.Permissions.Maintain, r.Permissions.Push:
		p = Write
	case r.Permissions.Pull:
		p = Read
	}
	return Repo{ID: string(r.ID), Path: r.FullName, NamespaceID: string(r.Owner.ID), NamespacePath: r.Owner.Login, Permission: p}
}

func (g *github) RepoByPath(ctx context.Context, token, path string) (Repo, error) {
	owner, name, ok := strings.Cut(path, "/")
	if !ok {
		return Repo{}, ErrNotFound
	}
	var r ghRepo
	if err := g.get(ctx, token, g.api("/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)), &r); err != nil {
		return Repo{}, err
	}
	return r.repo(), nil
}

func (g *github) RepoByID(ctx context.Context, token, id string) (Repo, error) {
	var r ghRepo
	if err := g.get(ctx, token, g.api("/repositories/"+url.PathEscape(id)), &r); err != nil {
		return Repo{}, err
	}
	return r.repo(), nil
}

// RepoAccess: GitHub reports pull for every reader of a public or internal repository, so pull is
// evidence only on private repositories. Otherwise ownership, a higher permission (triage and up come
// only from grants), direct collaboration or a team grant is required. Organization base
// permissions alone aren't checked: only organization owners can read them.
func (g *github) RepoAccess(ctx context.Context, token string, u User, id string) (Repo, error) {
	var r ghRepo
	if err := g.get(ctx, token, g.api("/repositories/"+url.PathEscape(id)), &r); err != nil {
		return Repo{}, err
	}
	repo := r.repo()
	p := r.Permissions
	switch {
	case string(r.Owner.ID) == u.ID && u.ID != "":
		repo.ExplicitRead = true
	case p.Admin || p.Maintain || p.Push || p.Triage:
		repo.ExplicitRead = true
	case !p.Pull:
	case !r.visibleToNonMembers():
		repo.ExplicitRead = true
	default:
		checks := []func() (bool, error){func() (bool, error) { return g.collaborator(ctx, token, string(r.ID)) }}
		if r.Owner.Type == "Organization" {
			checks = append(checks, func() (bool, error) { return g.teamGrant(ctx, token, r) })
		}
		ok, err := anyEvidence(checks...)
		if err != nil {
			return Repo{}, err
		}
		repo.ExplicitRead = ok
	}
	return repo, nil
}

// collaborator reports whether the token's user was added to the repository as a collaborator.
func (g *github) collaborator(ctx context.Context, token, id string) (bool, error) {
	for page := 1; page <= maxEvidencePages; page++ {
		var rs []struct {
			ID flexID `json:"id"`
		}
		u := g.api(fmt.Sprintf("/user/repos?affiliation=owner,collaborator&per_page=100&page=%d", page))
		if err := g.get(ctx, token, u, &rs); err != nil {
			return false, err
		}
		for _, r := range rs {
			if string(r.ID) == id {
				return true, nil
			}
		}
		if len(rs) < 100 {
			return false, nil
		}
	}
	return false, ErrEvidenceIncomplete
}

// teamGrant reports whether one of the token user's teams in the repository's organization has
// been granted access to it.
func (g *github) teamGrant(ctx context.Context, token string, r ghRepo) (bool, error) {
	owner := r.Owner.Login
	name := r.Name
	if name == "" {
		_, name, _ = strings.Cut(r.FullName, "/")
	}
	for page := 1; page <= maxEvidencePages; page++ {
		var teams []struct {
			Slug         string `json:"slug"`
			Organization struct {
				ID    flexID `json:"id"`
				Login string `json:"login"`
			} `json:"organization"`
		}
		if err := g.get(ctx, token, g.api(fmt.Sprintf("/user/teams?per_page=100&page=%d", page)), &teams); err != nil {
			return false, err
		}
		for _, t := range teams {
			// The organization's immutable ID, when reported, decides; a renamed or reused login can't.
			if o := t.Organization; o.ID != "" && r.Owner.ID != "" && o.ID != r.Owner.ID ||
				(o.ID == "" || r.Owner.ID == "") && !strings.EqualFold(o.Login, owner) {
				continue
			}
			ok, err := g.exists(ctx, token, g.api("/orgs/"+url.PathEscape(owner)+"/teams/"+url.PathEscape(t.Slug)+"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)))
			if err != nil || ok {
				return ok, err
			}
		}
		if len(teams) < 100 {
			return false, nil
		}
	}
	return false, ErrEvidenceIncomplete
}

// DisplayName: the github client also serves the fake forge.
func (g *github) DisplayName() string {
	if g.cfg.Type == config.ForgeGitHub {
		return "GitHub"
	}
	return "the forge"
}

func (g *github) SwitchAccountOptions() []oauth2.AuthCodeOption {
	if g.cfg.Type != config.ForgeGitHub {
		return nil
	}
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")}
}
