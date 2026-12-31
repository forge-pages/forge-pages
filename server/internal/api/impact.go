package api

import (
	"fmt"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/namespaces"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func (a *API) deploymentFor(p db.Project, d db.Deployment, perm forge.Permission) apitypes.Deployment {
	v := a.deploymentView(p, d)
	v.Capabilities.Rollback = perm >= forge.Write && d.Environment == projects.Production && d.Status != apitypes.DeploymentActive
	v.Capabilities.ViewFiles = perm >= filesPermission
	return v
}

// projectDeployment reads deployment {id} of a project the caller has the permission need on.
func (a *API) projectDeployment(r *request, need forge.Permission) (p db.Project, d db.Deployment, perm forge.Permission, err error) {
	if p, perm, err = a.projectWithPermission(r, need); err != nil {
		return p, d, perm, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return p, d, perm, err
	}
	d, err = a.Store.GetDeployment(r.ctx(), id)
	if store.IsNotFound(err) || err == nil && d.ProjectID != p.ID {
		err = deploymentNotFound()
	}
	return p, d, perm, err
}

func deploymentNotFound() error {
	return apierr.NotFound("deployment_not_found", "deployment not found")
}

func (a *API) getDeployment(r *request) (any, error) {
	p, d, perm, err := a.projectDeployment(r, forge.Read)
	if err != nil {
		return nil, err
	}
	v := a.deploymentFor(p, d, perm)
	switch {
	case d.Status != apitypes.DeploymentActive:
	case d.PreviewNumber != nil:
		v.SiteURL = a.Deploy.EnvironmentURL(p.Name, int(*d.PreviewNumber))
	default:
		v.SiteURL, err = a.Deploy.ProductionURLOf(r.ctx(), p)
	}
	return v, err
}

func (a *API) listMembers(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	caps := wire.MemberCapabilities{Remove: namespaces.MayRemoveMember(*pr.Account)}
	ns, err := a.Namespaces.Enabled(r.ctx(), r.URL.Query().Get("namespace"))
	if err != nil {
		return nil, err
	}
	members, err := a.Namespaces.MembersOf(r.ctx(), ns)
	if err != nil {
		return nil, err
	}
	out := make([]apitypes.NamespaceMember, 0, len(members))
	for _, m := range members {
		out = append(out, apitypes.NamespaceMember{
			Identity: m.Forge + "/" + m.Username, ForgeURL: a.Forges.Links(m.Forge).Owner(m.Username), AccountID: m.AccountID, AccountName: m.AccountName,
			Status: m.Status, JoinedAt: store.Time(m.JoinedAt), Capabilities: caps,
		})
	}
	return page(r, out, memberRows)
}

func (a *API) namespaceImpact(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	ns, err := a.Namespaces.AuthorizeDisable(r.ctx(), *pr.Account, r.URL.Query().Get("namespace"))
	if err != nil {
		return nil, err
	}
	ps, err := a.Namespaces.Affected(r.ctx(), *pr.Account, ns)
	if err != nil {
		return nil, err
	}
	out := []wire.Impact{}
	for _, p := range ps {
		out = append(out, wire.Impact{Kind: wire.ImpactKindProject, Name: p.Name, Action: wire.ImpactActionDisableDeploymentsOrDelete})
	}
	return page(r, out, impactRows)
}

func (a *API) userImpact(r *request) (any, error) {
	if _, err := r.admin(); err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	if _, err = a.Store.GetAccount(r.ctx(), id); store.IsNotFound(err) {
		return nil, apierr.NotFound("user_not_found", "account not found")
	} else if err != nil {
		return nil, err
	}
	tokens, err := a.Store.AccountTokenImpact(r.ctx(), id)
	if err != nil {
		return nil, err
	}
	out := []wire.Impact{}
	for _, t := range tokens {
		out = append(out, wire.Impact{Kind: wire.ImpactKindToken, Name: fmt.Sprintf("%s/%s #%d", t.Forge, t.RepoPath, t.ID), Action: wire.ImpactActionRevoke})
	}
	groups, err := a.Store.ListNamespaces(r.ctx())
	if err != nil {
		return nil, err
	}
	members, err := a.Store.ListNamespaceMembers(r.ctx())
	if err != nil {
		return nil, err
	}
	affected, remaining := map[int64]bool{}, map[int64]bool{}
	for _, m := range members {
		if m.AccountID == id {
			affected[m.NamespaceID] = true
		} else {
			remaining[m.NamespaceID] = true
		}
	}
	for _, g := range groups {
		if affected[g.ID] {
			action := wire.ImpactActionLeave
			if !remaining[g.ID] {
				action = wire.ImpactActionOrphan
				if g.Kind == "user" {
					action = wire.ImpactActionDisable
				}
			}
			out = append(out, wire.Impact{Kind: wire.ImpactKindNamespace, Name: g.Forge + "/" + g.Path, Action: action})
		}
	}
	return page(r, out, impactRows)
}
