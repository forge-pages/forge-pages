package forge

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
)

// gitlab implements gitlab.com and self-managed GitLab.
type gitlab struct{ base }

// GitLab access levels.
const (
	glReporter   = 20 // the lowest level that reads a private project's repository
	glDeveloper  = 30
	glMaintainer = 40
)

func (g *gitlab) OAuthConfig(redirectURL string) *oauth2.Config {
	return g.oauthConfig(redirectURL, oauth2.Endpoint{
		AuthURL:       g.cfg.URL + "/oauth/authorize",
		TokenURL:      g.cfg.URL + "/oauth/token",
		DeviceAuthURL: g.cfg.URL + "/oauth/authorize_device",
		AuthStyle:     oauth2.AuthStyleInParams,
	}, []string{"read_user", "read_api"})
}

func (g *gitlab) CurrentUser(ctx context.Context, token string) (User, error) {
	var u struct {
		ID       flexID `json:"id"`
		Username string `json:"username"`
	}
	if err := g.get(ctx, token, g.api("/user"), &u); err != nil {
		return User{}, err
	}
	return User{ID: string(u.ID), Username: u.Username}, nil
}

type glNamespace struct {
	ID       flexID `json:"id"`
	FullPath string `json:"full_path"`
	Kind     string `json:"kind"`
}

func (n glNamespace) ns() Namespace {
	kind := KindOrg
	if n.Kind == "user" {
		kind = KindUser
	}
	return Namespace{ID: string(n.ID), Path: n.FullPath, Kind: kind}
}

func (g *gitlab) PersonalNamespace(ctx context.Context, token string, u User) (Namespace, error) {
	return g.Namespace(ctx, token, u.Username)
}

func (g *gitlab) Namespace(ctx context.Context, token, path string) (Namespace, error) {
	var n glNamespace
	if err := g.get(ctx, token, g.api("/namespaces/"+url.PathEscape(path)), &n); err != nil {
		return Namespace{}, err
	}
	return n.ns(), nil
}

func (g *gitlab) NamespaceByID(ctx context.Context, token, id string) (Namespace, error) {
	if token != "" {
		var n glNamespace
		if err := g.get(ctx, token, g.api("/namespaces/"+url.PathEscape(id)), &n); err == nil {
			return n.ns(), nil
		} else if !errors.Is(err, ErrUnauthorized) {
			return Namespace{}, err
		}
	}
	// Anonymous fallback: public groups only.
	var grp struct {
		ID       flexID `json:"id"`
		FullPath string `json:"full_path"`
	}
	if err := g.get(ctx, "", g.api("/groups/"+url.PathEscape(id)+"?with_projects=false"), &grp); err != nil {
		return Namespace{}, err
	}
	return Namespace{ID: string(grp.ID), Path: grp.FullPath, Kind: KindOrg}, nil
}

func (g *gitlab) IsNamespaceAdmin(ctx context.Context, token string, u User, ns Namespace) (bool, error) {
	if ns.Kind == KindUser {
		return strings.EqualFold(ns.Path, u.Username), nil
	}
	var m struct {
		AccessLevel int `json:"access_level"`
	}
	err := g.get(ctx, token, g.api("/groups/"+url.PathEscape(ns.ID)+"/members/all/"+url.PathEscape(u.ID)), &m)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return m.AccessLevel >= glMaintainer, nil
}

type glProject struct {
	ID                flexID      `json:"id"`
	PathWithNamespace string      `json:"path_with_namespace"`
	Visibility        string      `json:"visibility"`
	Namespace         glNamespace `json:"namespace"`
	Permissions       struct {
		ProjectAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"project_access"`
		GroupAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"group_access"`
	} `json:"permissions"`
}

func (p glProject) repo() Repo {
	level := 0
	if a := p.Permissions.ProjectAccess; a != nil && a.AccessLevel > level {
		level = a.AccessLevel
	}
	if a := p.Permissions.GroupAccess; a != nil && a.AccessLevel > level {
		level = a.AccessLevel
	}
	perm := None
	switch {
	case level >= glMaintainer:
		perm = Admin
	case level >= glDeveloper:
		perm = Write
	case level >= 10:
		perm = Read
	case p.Visibility == "public" || p.Visibility == "internal":
		perm = Read
	}
	return Repo{ID: string(p.ID), Path: p.PathWithNamespace, NamespaceID: string(p.Namespace.ID), NamespacePath: p.Namespace.FullPath, Permission: perm}
}

func (g *gitlab) RepoByPath(ctx context.Context, token, path string) (Repo, error) {
	var p glProject
	if err := g.get(ctx, token, g.api("/projects/"+url.PathEscape(path)), &p); err != nil {
		return Repo{}, err
	}
	return p.repo(), nil
}

func (g *gitlab) RepoByID(ctx context.Context, token, id string) (Repo, error) {
	var p glProject
	if err := g.get(ctx, token, g.api("/projects/"+url.PathEscape(id)), &p); err != nil {
		return Repo{}, err
	}
	return p.repo(), nil
}

// RepoAccess: GitLab's project and group grants are checked before its visibility fallback. The
// project's own permissions show direct and parent group membership; members/all adds inherited and
// shared group access. Reporter is the lowest level that reads a private project's repository.
func (g *gitlab) RepoAccess(ctx context.Context, token string, u User, id string) (Repo, error) {
	var p glProject
	if err := g.get(ctx, token, g.api("/projects/"+url.PathEscape(id)), &p); err != nil {
		return Repo{}, err
	}
	repo := p.repo()
	if a := p.Permissions.ProjectAccess; a != nil && a.AccessLevel >= glReporter {
		repo.ExplicitRead = true
		return repo, nil
	}
	if a := p.Permissions.GroupAccess; a != nil && a.AccessLevel >= glReporter {
		repo.ExplicitRead = true
		return repo, nil
	}
	if u.ID == "" {
		return repo, nil
	}
	var m struct {
		AccessLevel int    `json:"access_level"`
		State       string `json:"state"`
	}
	err := g.get(ctx, token, g.api("/projects/"+url.PathEscape(id)+"/members/all/"+url.PathEscape(u.ID)), &m)
	switch {
	case errors.Is(err, ErrNotFound):
		return repo, nil
	case err != nil:
		return Repo{}, err
	}
	repo.ExplicitRead = m.AccessLevel >= glReporter && (m.State == "" || m.State == "active")
	return repo, nil
}

func (g *gitlab) DisplayName() string { return "GitLab" }

func (g *gitlab) SwitchAccountOptions() []oauth2.AuthCodeOption {
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "login")}
}
