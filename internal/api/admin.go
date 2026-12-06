package api

import (
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/internal/accounts"
	"github.com/forge-pages/forge-pages/internal/apierr"
	"github.com/forge-pages/forge-pages/internal/config"
	"github.com/forge-pages/forge-pages/internal/store/db"
)

type accountView struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func accountViewOf(a db.Account) accountView {
	return accountView{ID: a.ID, Name: a.Name, Role: a.Role, CreatedAt: ts(a.CreatedAt)}
}

type identityView struct {
	ID       int64  `json:"id"`
	Forge    string `json:"forge"`
	Username string `json:"username"`
	UserID   string `json:"user_id"`
	LoggedIn bool   `json:"logged_in"`
}

type userView struct {
	accountView
	Identities []identityView `json:"identities"`
}

func identityViewOf(i db.ForgeIdentity) identityView {
	return identityView{ID: i.ID, Forge: i.Forge, Username: i.Username, UserID: i.ForgeUserID, LoggedIn: len(i.AccessToken) > 0}
}

// GET /api/v1/me
func (a *API) me(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	ids, err := a.Store.ListAccountIdentities(r.ctx(), p.Account.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"account": accountViewOf(*p.Account), "identities": []identityView{}}
	var iv []identityView
	for _, i := range ids {
		iv = append(iv, identityViewOf(i))
	}
	if iv != nil {
		out["identities"] = iv
	}
	if p.Account.Role == accounts.RoleAdmin {
		n, err := a.Store.CountAdmins(r.ctx())
		if err != nil {
			return nil, err
		}
		out["admins"] = n
	}
	return out, nil
}

// DELETE /api/v1/me/identities/{id}: unlink one of your own forge identities.
func (a *API) unlinkIdentity(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	ident, err := a.Accounts.Unlink(r.ctx(), p.Account.ID, id)
	if err != nil {
		return nil, err
	}
	a.Perms.Invalidate(p.Account.ID)
	return identityViewOf(ident), nil
}

// ---- namespaces ----

type namespaceView struct {
	Namespace string `json:"namespace"`
	Forge     string `json:"forge"`
	Path      string `json:"path"`
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	EnabledBy *int64 `json:"enabled_by,omitempty"`
	// EnabledByName is empty when that account was removed since.
	EnabledByName string    `json:"enabled_by_name,omitempty"`
	EnabledAt     time.Time `json:"enabled_at"`
}

// namespaceViewOf renders a namespace; names maps account IDs to names.
func namespaceViewOf(n db.Namespace, names map[int64]string) namespaceView {
	v := namespaceView{
		Namespace: n.Forge + "/" + n.Path, Forge: n.Forge, Path: n.Path, ID: n.ForgeNamespaceID, Kind: n.Kind,
		EnabledBy: n.EnabledBy, EnabledAt: ts(n.EnabledAt),
	}
	if n.EnabledBy != nil {
		v.EnabledByName = names[*n.EnabledBy]
	}
	return v
}

// accountNames maps every account's ID to its name.
func (a *API) accountNames(r *request) (map[int64]string, error) {
	accs, err := a.Store.ListAccounts(r.ctx())
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(accs))
	for _, acc := range accs {
		names[acc.ID] = acc.Name
	}
	return names, nil
}

// GET /api/v1/namespaces
func (a *API) listNamespaces(r *request) (any, error) {
	if _, err := r.human(); err != nil {
		return nil, err
	}
	nss, err := a.Store.ListNamespaces(r.ctx())
	if err != nil {
		return nil, err
	}
	names, err := a.accountNames(r)
	if err != nil {
		return nil, err
	}
	out := []namespaceView{}
	for _, n := range nss {
		out = append(out, namespaceViewOf(n, names))
	}
	return out, nil
}

// POST /api/v1/namespaces {"namespace": "github.com/acme"}
func (a *API) enableNamespace(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	var body struct {
		Namespace string `json:"namespace"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	ns, err := a.Namespaces.Enable(r.ctx(), *p.Account, body.Namespace)
	if err != nil {
		return nil, err
	}
	r.status = 201
	return namespaceViewOf(ns, map[int64]string{p.Account.ID: p.Account.Name}), nil
}

// DELETE /api/v1/namespaces/{host}/{path...}?delete_projects=true
func (a *API) disableNamespace(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	del := r.URL.Query().Get("delete_projects") == "true"
	n, err := a.Namespaces.Disable(r.ctx(), *p.Account, r.PathValue("ns"), del)
	if err != nil {
		return nil, err
	}
	return map[string]any{"disabled": r.PathValue("ns"), "deleted_projects": n}, nil
}

// ---- invites ----

type inviteView struct {
	ID             int64      `json:"id"`
	Role           string     `json:"role"`
	Status         string     `json:"status"`
	CreatedBy      *int64     `json:"created_by,omitempty"`
	CreatedByName  string     `json:"created_by_name,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	RedeemedAt     *time.Time `json:"redeemed_at,omitempty"`
	RedeemedBy     *int64     `json:"redeemed_by,omitempty"`
	RedeemedByName string     `json:"redeemed_by_name,omitempty"`
	Code           string     `json:"code,omitempty"`
}

// inviteViewOf renders an invite; names maps account IDs to names (accounts removed since are left out).
func (a *API) inviteViewOf(i db.Invite, names map[int64]string) inviteView {
	status := "open"
	switch {
	case i.RedeemedAt != nil:
		status = "redeemed"
	case i.ExpiresAt < a.now().Unix():
		status = "expired"
	}
	name := func(id *int64) string {
		if id == nil {
			return ""
		}
		return names[*id]
	}
	return inviteView{
		ID: i.ID, Role: i.Role, Status: status, CreatedBy: i.CreatedBy, CreatedByName: name(i.CreatedBy), CreatedAt: ts(i.CreatedAt),
		ExpiresAt: ts(i.ExpiresAt), RedeemedAt: tsp(i.RedeemedAt), RedeemedBy: i.RedeemedBy, RedeemedByName: name(i.RedeemedBy),
	}
}

// GET /api/v1/invites
func (a *API) listInvites(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	is, err := a.Store.ListInvites(r.ctx())
	if err != nil {
		return nil, err
	}
	names, err := a.accountNames(r)
	if err != nil {
		return nil, err
	}
	out := []inviteView{}
	for _, i := range is {
		out = append(out, a.inviteViewOf(i, names))
	}
	return out, nil
}

// POST /api/v1/invites {"expires": "7d", "admin": false}
func (a *API) createInvite(r *request) (any, error) {
	p, err := r.admin()
	if err != nil {
		return nil, err
	}
	var body struct {
		Expires string `json:"expires"`
		Admin   bool   `json:"admin"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	ttl := 7 * 24 * time.Hour
	if body.Expires != "" {
		if ttl, err = config.ParseDuration(body.Expires); err != nil || ttl <= 0 {
			return nil, apierr.BadRequest("invalid_expiry", "expires must be a duration like 7d")
		}
	}
	role := accounts.RoleMember
	if body.Admin {
		role = accounts.RoleAdmin
	}
	inv, code, err := a.Accounts.CreateInvite(r.ctx(), *p.Account, role, ttl)
	if err != nil {
		return nil, err
	}
	v := a.inviteViewOf(inv, map[int64]string{p.Account.ID: p.Account.Name})
	v.Code = code
	r.status = 201
	return v, nil
}

// DELETE /api/v1/invites/{id}
func (a *API) revokeInvite(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	return nil, a.Accounts.RevokeInvite(r.ctx(), id)
}

// ---- users ----

// GET /api/v1/users
func (a *API) listUsers(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	accs, err := a.Store.ListAccounts(r.ctx())
	if err != nil {
		return nil, err
	}
	ids, err := a.Store.ListAllIdentities(r.ctx())
	if err != nil {
		return nil, err
	}
	byAcc := map[int64][]identityView{}
	for _, i := range ids {
		byAcc[i.AccountID] = append(byAcc[i.AccountID], identityViewOf(i))
	}
	out := []userView{}
	for _, acc := range accs {
		iv := byAcc[acc.ID]
		if iv == nil {
			iv = []identityView{}
		}
		out = append(out, userView{accountViewOf(acc), iv})
	}
	return out, nil
}

// PATCH /api/v1/users/{id} {"role": "admin"|"member", "name": "..."}: either or both fields.
func (a *API) patchUser(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	var body struct {
		Role *string `json:"role"`
		Name *string `json:"name"`
	}
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	if body.Role == nil && body.Name == nil {
		return nil, apierr.BadRequest("nothing_to_change", "set role, name or both")
	}
	if body.Name != nil { // check before changing anything
		if _, err := accounts.CleanName(*body.Name); err != nil {
			return nil, err
		}
	}
	var acc db.Account
	if body.Role != nil {
		if acc, err = a.Accounts.SetRole(r.ctx(), id, strings.ToLower(*body.Role)); err != nil {
			return nil, err
		}
	}
	if body.Name != nil {
		if acc, err = a.Accounts.SetName(r.ctx(), id, *body.Name); err != nil {
			return nil, err
		}
	}
	return accountViewOf(acc), nil
}

// DELETE /api/v1/users/{id}: revokes its sessions and the deploy tokens it created.
func (a *API) removeUser(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	if err := a.Accounts.Remove(r.ctx(), id); err != nil {
		return nil, err
	}
	a.Perms.Invalidate(id)
	return nil, nil
}
