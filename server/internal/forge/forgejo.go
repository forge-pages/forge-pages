package forge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/oauth2"

	"github.com/forge-pages/forge-pages/server/internal/config"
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
	Name        string    `json:"name"`
	FullName    string    `json:"full_name"`
	Private     bool      `json:"private"`
	Internal    bool      `json:"internal"`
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

// RepoAccess: Forgejo and Gitea report pull for every reader of a public (or internal) repository,
// so pull is evidence only on private ones. Otherwise ownership, push or admin, direct
// collaboration, or a team of the owning organization with access to the repository is required.
func (f *forgejo) RepoAccess(ctx context.Context, token string, u User, id string) (Repo, error) {
	var r fjRepo
	if err := f.get(ctx, token, f.api("/repositories/"+url.PathEscape(id)), &r); err != nil {
		return Repo{}, err
	}
	repo := r.repo()
	p := r.Permissions
	owner, name, _ := strings.Cut(r.FullName, "/")
	switch {
	case string(r.Owner.ID) == u.ID && u.ID != "":
		repo.ExplicitRead = true
	case p.Admin || p.Push:
		repo.ExplicitRead = true
	case !p.Pull:
	case r.Private && !r.Internal:
		repo.ExplicitRead = true
	default:
		ok, err := anyEvidence(
			func() (bool, error) {
				return f.exists(ctx, token, f.api("/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/collaborators/"+url.PathEscape(u.Username)))
			},
			func() (bool, error) { return f.teamGrant(ctx, token, r, owner, name) },
		)
		if err != nil {
			return Repo{}, err
		}
		repo.ExplicitRead = ok
	}
	return repo, nil
}

// teamGrant reports whether one of the token user's teams in the owning organization reads the
// repository's code. Being listed with the repository is not enough: a team whose units exclude
// code (e.g. issues only) grants no repository read.
func (f *forgejo) teamGrant(ctx context.Context, token string, r fjRepo, owner, name string) (bool, error) {
	for page := 1; page <= maxEvidencePages; page++ {
		var teams []fjTeam
		if err := f.get(ctx, token, f.api(fmt.Sprintf("/user/teams?limit=50&page=%d", page)), &teams); err != nil {
			return false, err
		}
		for _, t := range teams {
			if !t.ownedBy(r, owner) || !t.readsCode() {
				continue
			}
			if t.IncludesAllRepositories {
				return true, nil
			}
			ok, err := f.exists(ctx, token, f.api("/teams/"+url.PathEscape(string(t.ID))+"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)))
			if err != nil || ok {
				return ok, err
			}
		}
		if len(teams) < 50 {
			return false, nil
		}
	}
	return false, ErrEvidenceIncomplete
}

// fjTeam is a Forgejo/Gitea team as /user/teams lists it.
type fjTeam struct {
	ID                      flexID `json:"id"`
	IncludesAllRepositories bool   `json:"includes_all_repositories"`
	// Permission is none, read, write, admin or owner. Since Gitea 1.17 unit teams report "none"
	// and carry their access per unit in UnitsMap.
	Permission   string            `json:"permission"`
	Units        []string          `json:"units"`
	UnitsMap     map[string]string `json:"units_map"`
	Organization *struct {
		ID       flexID `json:"id"`
		Username string `json:"username"`
		Name     string `json:"name"`
	} `json:"organization"`
}

const fjCodeUnit = "repo.code"

// ownedBy reports whether the team belongs to the repository's owner, by immutable ID when the
// forge reports both, else by name.
func (t fjTeam) ownedBy(r fjRepo, owner string) bool {
	o := t.Organization
	if o == nil {
		return false
	}
	if o.ID != "" && r.Owner.ID != "" {
		return o.ID == r.Owner.ID
	}
	return strings.EqualFold(o.Username, owner) || strings.EqualFold(o.Name, owner)
}

// readsCode reports whether the team's access includes reading repository code.
func (t fjTeam) readsCode() bool {
	switch t.Permission {
	case "owner", "admin":
		return true
	}
	if len(t.UnitsMap) > 0 {
		switch t.UnitsMap[fjCodeUnit] {
		case "read", "write", "admin", "owner":
			return true
		}
		return false
	}
	if t.Units != nil && !slices.Contains(t.Units, fjCodeUnit) {
		return false
	}
	return t.Permission == "read" || t.Permission == "write"
}

func (f *forgejo) DisplayName() string {
	if f.cfg.Type == config.ForgeGitea {
		return "Gitea"
	}
	return "Forgejo"
}

// SwitchAccountOptions: Forgejo and Gitea have no account picker; signing out there switches.
func (f *forgejo) SwitchAccountOptions() []oauth2.AuthCodeOption { return nil }
