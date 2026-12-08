package forge

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
)

// forgejo implements Forgejo and Gitea (same API).
type forgejo struct{ base }

func (f *forgejo) OAuthConfig(redirectURL string) *oauth2.Config {
	return f.oauthConfig(redirectURL, oauth2.Endpoint{
		AuthURL:   f.cfg.URL + "/login/oauth/authorize",
		TokenURL:  f.cfg.URL + "/login/oauth/access_token",
		AuthStyle: oauth2.AuthStyleInParams,
	}, []string{"read:user", "read:organization", "read:repository"})
}

type fjAccount struct {
	ID       flexID `json:"id"`
	Login    string `json:"login"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (a fjAccount) login() string {
	if a.Login != "" {
		return a.Login
	}
	if a.Username != "" {
		return a.Username
	}
	return a.Name
}

func (f *forgejo) CurrentUser(ctx context.Context, token string) (User, error) {
	var u fjAccount
	if err := f.get(ctx, token, f.api("/user"), &u); err != nil {
		return User{}, err
	}
	return User{ID: string(u.ID), Username: u.login()}, nil
}

func (f *forgejo) PersonalNamespace(_ context.Context, _ string, u User) (Namespace, error) {
	return Namespace{ID: u.ID, Path: u.Username, Kind: KindUser}, nil
}

func (f *forgejo) Namespace(ctx context.Context, token, path string) (Namespace, error) {
	var a fjAccount
	err := f.get(ctx, token, f.api("/orgs/"+url.PathEscape(path)), &a)
	if err == nil {
		return Namespace{ID: string(a.ID), Path: a.login(), Kind: KindOrg}, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Namespace{}, err
	}
	if err := f.get(ctx, token, f.api("/users/"+url.PathEscape(path)), &a); err != nil {
		return Namespace{}, err
	}
	return Namespace{ID: string(a.ID), Path: a.login(), Kind: KindUser}, nil
}

func (f *forgejo) NamespaceByID(context.Context, string, string) (Namespace, error) {
	return Namespace{}, errors.New("namespace lookup by ID is not needed for Forgejo/Gitea")
}

func (f *forgejo) IsNamespaceAdmin(ctx context.Context, token string, u User, ns Namespace) (bool, error) {
	if ns.Kind == KindUser {
		return ns.ID == u.ID, nil
	}
	var p struct {
		IsOwner bool `json:"is_owner"`
		IsAdmin bool `json:"is_admin"`
	}
	err := f.get(ctx, token, f.api("/users/"+url.PathEscape(u.Username)+"/orgs/"+url.PathEscape(ns.Path)+"/permissions"), &p)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return p.IsOwner || p.IsAdmin, nil
}

type fjRepo struct {
	ID          flexID    `json:"id"`
	FullName    string    `json:"full_name"`
	Owner       fjAccount `json:"owner"`
	Permissions struct {
		Admin bool `json:"admin"`
		Push  bool `json:"push"`
		Pull  bool `json:"pull"`
	} `json:"permissions"`
}

func (r fjRepo) repo() Repo {
	p := None
	switch {
	case r.Permissions.Admin:
		p = Admin
	case r.Permissions.Push:
		p = Write
	case r.Permissions.Pull:
		p = Read
	}
	return Repo{ID: string(r.ID), Path: r.FullName, NamespaceID: string(r.Owner.ID), NamespacePath: r.Owner.login(), Permission: p}
}

func (f *forgejo) RepoByPath(ctx context.Context, token, path string) (Repo, error) {
	owner, name, ok := strings.Cut(path, "/")
	if !ok {
		return Repo{}, ErrNotFound
	}
	var r fjRepo
	if err := f.get(ctx, token, f.api("/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)), &r); err != nil {
		return Repo{}, err
	}
	return r.repo(), nil
}

func (f *forgejo) RepoByID(ctx context.Context, token, id string) (Repo, error) {
	var r fjRepo
	if err := f.get(ctx, token, f.api("/repositories/"+url.PathEscape(id)), &r); err != nil {
		return Repo{}, err
	}
	return r.repo(), nil
}
