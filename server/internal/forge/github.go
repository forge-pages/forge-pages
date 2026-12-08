package forge

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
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
	FullName    string    `json:"full_name"`
	Owner       ghAccount `json:"owner"`
	Permissions struct {
		Admin    bool `json:"admin"`
		Maintain bool `json:"maintain"`
		Push     bool `json:"push"`
		Pull     bool `json:"pull"`
	} `json:"permissions"`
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
