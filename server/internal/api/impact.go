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

func deploymentFor(d db.Deployment, perm forge.Permission) apitypes.Deployment {
	v := deploymentViewOf(d)
	v.Capabilities.Rollback = perm >= forge.Write && d.Environment == projects.Production && d.Status != apitypes.DeploymentActive
	return v
}

func (a *API) getDeployment(r *request) (any, error) {
	p, perm, err := a.projectWithPermission(r, forge.Read)
	if err != nil {
		return nil, err
	}
	id, err := r.intPath("id")
	if err != nil {
		return nil, err
	}
	d, err := a.Store.GetDeployment(r.ctx(), id)
	if store.IsNotFound(err) || err == nil && d.ProjectID != p.ID {
		return nil, apierr.NotFound("deployment_not_found", "deployment not found")
	}
	return deploymentFor(d, perm), err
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
			Identity: m.Forge + "/" + m.Username, AccountID: m.AccountID, AccountName: m.AccountName,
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
	ps, err := a.Namespaces.ProjectsIn(r.ctx(), ns)
	if err != nil {
		return nil, err
	}
	out := []wire.Impact{}
	var lastErr error
	for _, p := range ps {
		// An identity that can't be asked doesn't hide what the others may see.
		res, err := a.Perms.Of(r.ctx(), *pr.Account, repoOf(p))
		if res.Permission >= forge.Read {
			out = append(out, wire.Impact{Kind: wire.ImpactKindProject, Name: p.Name, Action: wire.ImpactActionDisableDeploymentsOrDelete})
		} else if err != nil {
			lastErr = err
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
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
