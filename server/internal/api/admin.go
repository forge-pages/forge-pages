package api

import (
	"net/http"
	"slices"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func accountViewOf(a db.Account) apitypes.Account {
	return apitypes.Account{ID: a.ID, Name: a.Name, Role: a.Role, CreatedAt: store.Time(a.CreatedAt)}
}

func (a *API) identityView(i db.ForgeIdentity) apitypes.Identity {
	return apitypes.Identity{
		ID: i.ID, Forge: i.Forge, Username: i.Username, UserID: i.ForgeUserID, LoggedIn: len(i.AccessToken) > 0,
		ForgeURL: a.Forges.Links(i.Forge).Owner(i.Username),
	}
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
	out := apitypes.Me{Account: accountViewOf(*p.Account), Identities: []apitypes.Identity{}}
	for _, i := range ids {
		out.Identities = append(out.Identities, a.identityView(i))
	}
	if p.Account.Role == accounts.RoleAdmin {
		n, err := a.Store.CountAdmins(r.ctx())
		if err != nil {
			return nil, err
		}
		admins := int(n)
		out.Admins = &admins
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
	return a.identityView(ident), nil
}

// ---- namespaces ----

// namespaceRow renders a namespace; names maps account IDs to names. canDisable reports whether
// the caller may disable it (namespaces.Service.CanDisable).
func (a *API) namespaceRow(n db.Namespace, names map[int64]string, memberCount int, canDisable bool) apitypes.Namespace {
	v := apitypes.Namespace{
		Namespace: n.Forge + "/" + n.Path, Forge: n.Forge, Path: n.Path, ID: n.ForgeNamespaceID, Kind: n.Kind,
		EnabledBy: n.EnabledBy, EnabledAt: store.Time(n.EnabledAt), MemberCount: memberCount,
		ForgeURL: a.Forges.Links(n.Forge).Owner(n.Path),
	}
	if n.EnabledBy != nil {
		v.EnabledByName = names[*n.EnabledBy]
	}
	v.Capabilities.Delete = canDisable
	return v
}

// accountNames maps the given accounts' IDs to their names (accounts removed since are left out).
func (a *API) accountNames(r *request, ids ...*int64) (map[int64]string, error) {
	names := map[int64]string{}
	for _, id := range ids {
		if id == nil {
			continue
		}
		if _, done := names[*id]; done {
			continue
		}
		acc, err := a.Store.GetAccount(r.ctx(), *id)
		if store.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		names[acc.ID] = acc.Name
	}
	return names, nil
}

// namespaceView renders one namespace with its member count.
func (a *API) namespaceView(r *request, n db.Namespace) (apitypes.Namespace, error) {
	names, err := a.accountNames(r, n.EnabledBy)
	if err != nil {
		return apitypes.Namespace{}, err
	}
	members, err := a.Store.ListNamespaceMembersOf(r.ctx(), n.ID)
	if err != nil {
		return apitypes.Namespace{}, err
	}
	v := a.namespaceRow(n, names, len(members), a.Namespaces.CanDisable(r.ctx(), *r.principal.Account, n))
	v.Member = slices.ContainsFunc(members, func(m db.ListNamespaceMembersOfRow) bool { return m.AccountID == r.principal.Account.ID })
	return v, nil
}

// GET /api/v1/namespaces: every enabled namespace (spec 2.3), paged in the database.
func (a *API) listNamespaces(r *request) (any, error) {
	if _, err := r.human(); err != nil {
		return nil, err
	}
	p, err := parsePage(r, []string{"namespace", "enabled_at"}, "asc")
	if err != nil {
		return nil, err
	}
	total, err := a.Store.CountNamespacesPage(r.ctx(), p.search)
	if err != nil {
		return nil, err
	}
	rows, err := a.Store.ListNamespacesPage(r.ctx(), db.ListNamespacesPageParams{
		Sort: p.sort, Descending: p.descInt(), Search: p.search, PageOffset: p.offset(), PageLimit: p.limit(),
	})
	if err != nil {
		return nil, err
	}
	enablers := make([]*int64, len(rows))
	for i, row := range rows {
		enablers[i] = row.EnabledBy
	}
	names, err := a.accountNames(r, enablers...)
	if err != nil {
		return nil, err
	}
	nss := make([]db.Namespace, len(rows))
	for i, row := range rows {
		nss[i] = db.Namespace{ID: row.ID, Forge: row.Forge, ForgeNamespaceID: row.ForgeNamespaceID, Path: row.Path, Kind: row.Kind, EnabledBy: row.EnabledBy, EnabledAt: row.EnabledAt, CheckedAt: row.CheckedAt}
	}
	canDisable := a.Namespaces.CanDisableAll(r.ctx(), *r.principal.Account, nss)
	out := make([]apitypes.Namespace, len(rows))
	for i, row := range rows {
		out[i] = a.namespaceRow(nss[i], names, int(row.MemberCount), canDisable[i])
	}
	return sqlPage(p, out, total), nil
}

// GET /api/v1/namespaces/{host}/{path...}: one enabled namespace, like a list row.
func (a *API) getNamespace(r *request) (any, error) {
	if _, err := r.human(); err != nil {
		return nil, err
	}
	n, err := a.Namespaces.Enabled(r.ctx(), r.PathValue("ns"))
	if err != nil {
		return nil, err
	}
	return a.namespaceView(r, n)
}

// POST /api/v1/namespaces {"namespace": "github.com/acme"}: enables it, or joins it when it's
// enabled already.
func (a *API) enableNamespace(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	var body apitypes.NamespaceEnableRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	res, err := a.Namespaces.Enable(r.ctx(), *p.Account, body.Namespace, body.Identity)
	if err != nil {
		return nil, err
	}
	v, err := a.namespaceView(r, res.Namespace)
	if err != nil {
		return nil, err
	}
	v.Result = res.Result
	if res.Result == namespaces.Enabled {
		r.status = http.StatusCreated
	}
	return v, nil
}

// DELETE /api/v1/namespaces/{host}/{path...}?delete_projects=true
func (a *API) disableNamespace(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	del := r.URL.Query().Get("delete_projects") == "true"
	n, err := a.Namespaces.Disable(r.ctx(), *p.Account, r.PathValue("ns"), del)
	if err != nil && n > 0 {
		return nil, apierr.Conflict("partial_deletion", "deleted %d projects before disabling the namespace failed; review the remaining projects and retry", n)
	}
	if err != nil {
		return nil, err
	}
	return apitypes.NamespaceDisabled{Disabled: r.PathValue("ns"), DeletedProjects: n}, nil
}

// DELETE /api/v1/memberships/{host}/{path...}: leave a namespace. With ?identity=<host>/<username>,
// an admin removes that member instead.
func (a *API) endMembership(r *request) (any, error) {
	p, err := r.human()
	if err != nil {
		return nil, err
	}
	ref := r.PathValue("ns")
	var res namespaces.MembershipChange
	if identity := r.URL.Query().Get("identity"); identity != "" {
		res, err = a.Namespaces.RemoveMember(r.ctx(), *p.Account, ref, identity)
	} else {
		res, err = a.Namespaces.Leave(r.ctx(), *p.Account, ref)
	}
	if err != nil {
		return nil, err
	}
	return apitypes.MembershipChange{
		Namespace: res.Namespace.Forge + "/" + res.Namespace.Path, Members: res.Members,
		Orphaned: res.Namespace.Kind != forge.KindUser && res.Members == 0, Disabled: res.Disabled,
	}, nil
}

// ---- invites ----

// inviteViewOf renders an invite as of now; names maps account IDs to names (accounts removed since are left out).
func inviteViewOf(i db.Invite, now int64, names map[int64]string) apitypes.Invite {
	status := apitypes.InviteOpen
	switch {
	case i.RedeemedAt != nil:
		status = apitypes.InviteRedeemed
	case i.ExpiresAt <= now:
		status = apitypes.InviteExpired
	}
	name := func(id *int64) string {
		if id == nil {
			return ""
		}
		return names[*id]
	}
	return apitypes.Invite{
		ID: i.ID, Role: i.Role, Status: status, CreatedBy: i.CreatedBy, CreatedByName: name(i.CreatedBy), CreatedAt: store.Time(i.CreatedAt),
		ExpiresAt: store.Time(i.ExpiresAt), RedeemedAt: store.TimePtr(i.RedeemedAt), RedeemedBy: i.RedeemedBy, RedeemedByName: name(i.RedeemedBy),
	}
}

// GET /api/v1/invites: paged in the database (admins see every invite).
func (a *API) listInvites(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	p, err := parsePage(r, []string{"created_at", "id", "expires_at"}, "desc")
	if err != nil {
		return nil, err
	}
	now := a.Now().Unix()
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "redeemed" && status != "expired" {
		return nil, apierr.BadRequest("invalid_status", "Unknown invite status.")
	}
	total, err := a.Store.CountInvitesPage(r.ctx(), db.CountInvitesPageParams{Search: p.search, Status: status, Now: now})
	if err != nil {
		return nil, err
	}
	is, err := a.Store.ListInvitesPage(r.ctx(), db.ListInvitesPageParams{
		Sort: p.sort, Descending: p.descInt(), Search: p.search, Status: status, Now: now, PageOffset: p.offset(), PageLimit: p.limit(),
	})
	if err != nil {
		return nil, err
	}
	var ids []*int64
	for _, i := range is {
		ids = append(ids, i.CreatedBy, i.RedeemedBy)
	}
	names, err := a.accountNames(r, ids...)
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.Invite, 0, len(is))
	for _, i := range is {
		out = append(out, inviteViewOf(i, now, names))
	}
	return sqlPage(p, out, total), nil
}

// POST /api/v1/invites {"expires": "7d", "admin": false}
func (a *API) createInvite(r *request) (any, error) {
	p, err := r.admin()
	if err != nil {
		return nil, err
	}
	var body apitypes.InviteCreateRequest
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	ttl := accounts.DefaultInviteTTL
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
	v := inviteViewOf(inv, a.Now().Unix(), map[int64]string{p.Account.ID: p.Account.Name})
	v.Code = code
	if a.Cfg.Web.Enabled {
		v.BrowserURL = a.Cfg.PublicURL + "/login#invite=" + code
	}
	r.status = http.StatusCreated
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

// GET /api/v1/users: paged in the database (admins see every account).
func (a *API) listUsers(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	p, err := parsePage(r, []string{"name", "created_at", "id"}, "asc")
	if err != nil {
		return nil, err
	}
	total, err := a.Store.CountAccountsPage(r.ctx(), p.search)
	if err != nil {
		return nil, err
	}
	accs, err := a.Store.ListAccountsPage(r.ctx(), db.ListAccountsPageParams{
		Sort: p.sort, Descending: p.descInt(), Search: p.search, PageOffset: p.offset(), PageLimit: p.limit(),
	})
	if err != nil {
		return nil, err
	}
	accIDs := make([]int64, len(accs))
	for i, acc := range accs {
		accIDs[i] = acc.ID
	}
	ids, err := a.Store.ListIdentitiesOfAccounts(r.ctx(), accIDs)
	if err != nil {
		return nil, err
	}
	byAcc := map[int64][]apitypes.Identity{}
	for _, i := range ids {
		byAcc[i.AccountID] = append(byAcc[i.AccountID], a.identityView(i))
	}
	personal, err := a.Store.ListPersonalNamespaces(r.ctx())
	if err != nil {
		return nil, err
	}
	nsByAcc := map[int64][]string{}
	for _, n := range personal {
		nsByAcc[n.AccountID] = append(nsByAcc[n.AccountID], n.Forge+"/"+n.Path)
	}
	admins, err := a.Store.CountAdmins(r.ctx())
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.User, 0, len(accs))
	for _, acc := range accs {
		iv := byAcc[acc.ID]
		if iv == nil {
			iv = []apitypes.Identity{}
		}
		ns := nsByAcc[acc.ID]
		if ns == nil {
			ns = []string{}
		}
		u := apitypes.User{Account: accountViewOf(acc), Identities: iv, PersonalNamespaces: ns}
		u.Capabilities.Update = true
		u.Capabilities.Delete = acc.Role != accounts.RoleAdmin || admins > 1
		out = append(out, u)
	}
	return sqlPage(p, out, total), nil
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
	var body apitypes.UserPatch
	if err := r.decode(&body); err != nil {
		return nil, err
	}
	acc, err := a.Accounts.Update(r.ctx(), id, accounts.Patch{Role: body.Role, Name: body.Name})
	if err != nil {
		return nil, err
	}
	return accountViewOf(acc), nil
}

// DELETE /api/v1/users/{id}: revokes its sessions and the project tokens it created, disables its
// personal namespaces and ends its namespace memberships.
func (a *API) removeUser(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	return nil, a.Accounts.Remove(r.ctx(), id)
}
