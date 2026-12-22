package api

import (
	"context"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// ---- server ----

// ServerInfo describes the server; it needs no login.
func (c *Client) ServerInfo(ctx context.Context) (apitypes.ServerInfo, error) {
	request, err := wire.NewServerInfoRequest(c.base())
	return execute[apitypes.ServerInfo](ctx, c, request, err)
}

// Forges lists the configured forges; it needs no login.
func (c *Client) Forges(ctx context.Context) ([]apitypes.Forge, error) {
	request, err := wire.NewListForgesRequest(c.base())
	return execute[[]apitypes.Forge](ctx, c, request, err)
}

// LoginForges lists the hosts of the forges people can log in with.
func (c *Client) LoginForges(ctx context.Context) ([]apitypes.Forge, error) {
	fs, err := c.Forges(ctx)
	var out []apitypes.Forge
	for _, f := range fs {
		if f.Login {
			out = append(out, f)
		}
	}
	return out, err
}

// ---- login and account ----

// StartLogin starts a login; with the token of a session, it links an identity to that account.
func (c *Client) StartLogin(ctx context.Context, req apitypes.LoginStartRequest) (apitypes.LoginStart, error) {
	request, err := wire.NewLoginStartRequest(c.base(), req)
	return execute[apitypes.LoginStart](ctx, c, request, err)
}

// PollLogin asks for a login's state.
func (c *Client) PollLogin(ctx context.Context, req apitypes.LoginPollRequest) (apitypes.LoginPoll, error) {
	request, err := wire.NewLoginPollRequest(c.base(), req)
	return execute[apitypes.LoginPoll](ctx, c, request, err)
}

// Logout revokes the session.
func (c *Client) Logout(ctx context.Context) error {
	request, err := wire.NewLogoutRequest(c.base(), nil)
	return c.sendEmpty(ctx, request, err)
}

// Me is the logged-in account with its identities.
func (c *Client) Me(ctx context.Context) (apitypes.Me, error) {
	request, err := wire.NewMeRequest(c.base())
	return execute[apitypes.Me](ctx, c, request, err)
}

// UnlinkIdentity unlinks one of your identities.
func (c *Client) UnlinkIdentity(ctx context.Context, id int64) (apitypes.Identity, error) {
	request, err := wire.NewUnlinkIdentityRequest(c.base(), id, nil)
	return execute[apitypes.Identity](ctx, c, request, err)
}

// ---- projects ----

// Projects lists the projects you can read.
func (c *Client) Projects(ctx context.Context, opts ListOptions) (List[apitypes.Project], error) {
	request, buildErr := wire.NewListProjectsRequest(c.base(), nil)
	return collect[apitypes.Project](ctx, c, opts, request, buildErr)
}

// Project gets a project by name or <host>/<owner>/<repo>.
func (c *Client) Project(ctx context.Context, ref string) (apitypes.Project, error) {
	request, err := wire.NewGetProjectRequest(c.base(), ref)
	return execute[apitypes.Project](ctx, c, request, err)
}

// PatchProject changes a project's settings. The result holds passwords the server generated, once.
func (c *Client) PatchProject(ctx context.Context, ref string, patch apitypes.ProjectPatch) (apitypes.ProjectWriteResult, error) {
	request, err := wire.NewPatchProjectRequest(c.base(), ref, nil, patch)
	return execute[apitypes.ProjectWriteResult](ctx, c, request, err)
}

// CreateProject registers a repository's project before its first deploy.
func (c *Client) CreateProject(ctx context.Context, req apitypes.ProjectCreateRequest) (apitypes.ProjectWriteResult, error) {
	request, err := wire.NewCreateProjectRequest(c.base(), nil, req)
	return execute[apitypes.ProjectWriteResult](ctx, c, request, err)
}

// ProjectAccess is a project's access configuration with the previews that have their own.
type ProjectAccess struct {
	apitypes.ProjectAccess
	Overrides []apitypes.PreviewAccess `json:"overrides"`
}

// Access is a project's access configuration, including PR overrides set before their first deploy.
func (c *Client) Access(ctx context.Context, ref string) (ProjectAccess, error) {
	request, buildErr := wire.NewGetAccessRequest(c.base(), ref)
	summary, err := execute[apitypes.ProjectAccess](ctx, c, request, buildErr)
	a := ProjectAccess{ProjectAccess: summary, Overrides: []apitypes.PreviewAccess{}}
	if err != nil || a.OverrideCount == 0 {
		return a, err
	}
	previews, err := c.Previews(ctx, ref, ListOptions{})
	if err != nil {
		return a, err
	}
	for _, v := range previews.Items {
		if v.Access != nil && v.Access.Configured != "inherit" {
			a.Overrides = append(a.Overrides, apitypes.PreviewAccess{Number: v.Number, EnvironmentAccess: *v.Access})
		}
	}
	return a, nil
}

// SetProductionAccess sets production's access (repo admins).
func (c *Client) SetProductionAccess(ctx context.Context, ref string, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	request, err := wire.NewPutProductionAccessRequest(c.base(), ref, nil, u)
	return execute[apitypes.AccessResult](ctx, c, request, err)
}

// SetPreviewDefaultAccess sets the access previews inherit (repo admins).
func (c *Client) SetPreviewDefaultAccess(ctx context.Context, ref string, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	request, err := wire.NewPutPreviewsAccessRequest(c.base(), ref, nil, u)
	return execute[apitypes.AccessResult](ctx, c, request, err)
}

// PreviewAccess is one PR's access, also before its first deploy.
func (c *Client) PreviewAccess(ctx context.Context, ref string, n int64) (apitypes.PreviewAccess, error) {
	request, err := wire.NewGetPreviewAccessRequest(c.base(), ref, n)
	return execute[apitypes.PreviewAccess](ctx, c, request, err)
}

// SetPreviewAccess sets one PR's access (repo writers), also before its first deploy.
func (c *Client) SetPreviewAccess(ctx context.Context, ref string, n int64, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	request, err := wire.NewPutPreviewAccessRequest(c.base(), ref, n, nil, u)
	return execute[apitypes.AccessResult](ctx, c, request, err)
}

// DeleteProject deletes a project with its deployments, previews and project tokens.
func (c *Client) DeleteProject(ctx context.Context, ref string) error {
	request, err := wire.NewDeleteProjectRequest(c.base(), ref, nil)
	return c.sendEmpty(ctx, request, err)
}

// Deployments lists a project's retained deployments.
func (c *Client) Deployments(ctx context.Context, ref string, opts ListOptions) (List[apitypes.Deployment], error) {
	request, buildErr := wire.NewListDeploymentsRequest(c.base(), ref, nil)
	return collect[apitypes.Deployment](ctx, c, opts, request, buildErr)
}

// Deployment returns one of a project's deployments.
func (c *Client) Deployment(ctx context.Context, ref string, id int64) (apitypes.Deployment, error) {
	request, err := wire.NewGetDeploymentRequest(c.base(), ref, id)
	return execute[apitypes.Deployment](ctx, c, request, err)
}

// Rollback reactivates production deployment id (0: the previous one).
func (c *Client) Rollback(ctx context.Context, ref string, id int64) (apitypes.RollbackResult, error) {
	request, err := wire.NewRollbackRequest(c.base(), ref, nil, apitypes.RollbackRequest{DeploymentID: id})
	return execute[apitypes.RollbackResult](ctx, c, request, err)
}

// Previews lists a project's previews.
func (c *Client) Previews(ctx context.Context, ref string, opts ListOptions) (List[apitypes.Preview], error) {
	request, buildErr := wire.NewListPreviewsRequest(c.base(), ref, nil)
	return collect[apitypes.Preview](ctx, c, opts, request, buildErr)
}

// DeletePreview deletes pull/merge request n's preview. CI callers pass
// apitypes.CurrentRepoProject as ref.
func (c *Client) DeletePreview(ctx context.Context, ref string, n int64) (apitypes.PreviewDeleted, error) {
	request, err := wire.NewDeletePreviewRequest(c.base(), ref, n, nil)
	return execute[apitypes.PreviewDeleted](ctx, c, request, err)
}

// Tokens lists a repository's project tokens.
func (c *Client) Tokens(ctx context.Context, ref string, opts ListOptions) (List[apitypes.ProjectToken], error) {
	request, buildErr := wire.NewListTokensRequest(c.base(), ref, nil)
	return collect[apitypes.ProjectToken](ctx, c, opts, request, buildErr)
}

// CreateToken creates a project token; the result holds the secret, shown only once.
func (c *Client) CreateToken(ctx context.Context, ref string, req apitypes.TokenCreateRequest) (apitypes.ProjectToken, error) {
	request, err := wire.NewCreateTokenRequest(c.base(), ref, nil, req)
	return execute[apitypes.ProjectToken](ctx, c, request, err)
}

// RevokeToken revokes a project token.
func (c *Client) RevokeToken(ctx context.Context, id int64) error {
	request, err := wire.NewRevokeTokenRequest(c.base(), id, nil)
	return c.sendEmpty(ctx, request, err)
}

// Domain lists the project's custom domains and their verification state.
func (c *Client) Domain(ctx context.Context, ref string) (apitypes.DomainStatus, error) {
	request, err := wire.NewDomainStatusRequest(c.base(), ref)
	return execute[apitypes.DomainStatus](ctx, c, request, err)
}

// RecheckDomain checks the DNS of one custom domain now, or of all of them when domain is empty.
func (c *Client) RecheckDomain(ctx context.Context, ref, domain string) (apitypes.DomainStatus, error) {
	request, err := wire.NewDomainRecheckRequest(c.base(), ref, nil, apitypes.DomainRecheckRequest{Domain: domain})
	return execute[apitypes.DomainStatus](ctx, c, request, err)
}

// ---- namespaces ----

// Namespaces lists the enabled namespaces with their members.
func (c *Client) Namespaces(ctx context.Context, opts ListOptions) (List[apitypes.Namespace], error) {
	request, buildErr := wire.NewListNamespacesRequest(c.base(), nil)
	return collect[apitypes.Namespace](ctx, c, opts, request, buildErr)
}

// Namespace fetches one enabled namespace ("<host>/<path>").
func (c *Client) Namespace(ctx context.Context, ns string) (apitypes.Namespace, error) {
	req, err := wire.NewGetNamespaceRequest(c.base(), strings.Trim(ns, "/"))
	return execute[apitypes.Namespace](ctx, c, req, err)
}

// EnableNamespace enables a namespace, or joins it when it's enabled already. identity
// (<host>/<username>) selects which of your owner identities becomes the member; "" adds each.
func (c *Client) EnableNamespace(ctx context.Context, ns, identity string) (apitypes.Namespace, error) {
	request, err := wire.NewEnableNamespaceRequest(c.base(), nil, apitypes.NamespaceEnableRequest{Namespace: ns, Identity: identity})
	return execute[apitypes.Namespace](ctx, c, request, err)
}

// DisableNamespace disables a namespace, deleting its projects too with deleteProjects.
func (c *Client) DisableNamespace(ctx context.Context, ns string, deleteProjects bool) (apitypes.NamespaceDisabled, error) {
	params := &wire.DisableNamespaceParams{}
	if deleteProjects {
		params.DeleteProjects = &deleteProjects
	}
	req, err := wire.NewDisableNamespaceRequest(c.base(), strings.Trim(ns, "/"), params)
	return execute[apitypes.NamespaceDisabled](ctx, c, req, err)
}

// LeaveNamespace ends your identities' membership of a namespace.
func (c *Client) LeaveNamespace(ctx context.Context, ns string) (apitypes.MembershipChange, error) {
	req, err := wire.NewEndMembershipRequest(c.base(), strings.Trim(ns, "/"), nil)
	return execute[apitypes.MembershipChange](ctx, c, req, err)
}

// RemoveMember removes a member identity from a namespace (admins).
func (c *Client) RemoveMember(ctx context.Context, ns, identity string) (apitypes.MembershipChange, error) {
	req, err := wire.NewEndMembershipRequest(c.base(), strings.Trim(ns, "/"), &wire.EndMembershipParams{Identity: &identity})
	return execute[apitypes.MembershipChange](ctx, c, req, err)
}

// ---- certificates (admins) ----

// TLS lists the certificates the server manages.
func (c *Client) TLS(ctx context.Context, opts ListOptions) (List[apitypes.TLSStatus], error) {
	request, buildErr := wire.NewTLSInventoryRequest(c.base(), nil)
	return collect[apitypes.TLSStatus](ctx, c, opts, request, buildErr)
}

// RetryTLS tries to provision one certificate now; a healthy one just returns its status.
func (c *Client) RetryTLS(ctx context.Context, hostname string) (apitypes.TLSStatus, error) {
	request, err := wire.NewTLSRetryRequest(c.base(), nil, apitypes.TLSRetryRequest{Hostname: hostname})
	return execute[apitypes.TLSStatus](ctx, c, request, err)
}

// ---- invites and users (admins) ----

// Invites lists the invites.
func (c *Client) Invites(ctx context.Context, opts ListOptions) (List[apitypes.Invite], error) {
	request, buildErr := wire.NewListInvitesRequest(c.base(), nil)
	return collect[apitypes.Invite](ctx, c, opts, request, buildErr)
}

// CreateInvite creates an invite; the result holds its code, shown only once.
func (c *Client) CreateInvite(ctx context.Context, req apitypes.InviteCreateRequest) (apitypes.Invite, error) {
	request, err := wire.NewCreateInviteRequest(c.base(), nil, req)
	return execute[apitypes.Invite](ctx, c, request, err)
}

// RevokeInvite revokes an invite.
func (c *Client) RevokeInvite(ctx context.Context, id int64) error {
	request, err := wire.NewRevokeInviteRequest(c.base(), id, nil)
	return c.sendEmpty(ctx, request, err)
}

// Users lists the accounts with their identities.
func (c *Client) Users(ctx context.Context, opts ListOptions) (List[apitypes.User], error) {
	request, buildErr := wire.NewListUsersRequest(c.base(), nil)
	return collect[apitypes.User](ctx, c, opts, request, buildErr)
}

// PatchUser changes an account's role or name.
func (c *Client) PatchUser(ctx context.Context, id int64, patch apitypes.UserPatch) (apitypes.Account, error) {
	request, err := wire.NewPatchUserRequest(c.base(), id, nil, patch)
	return execute[apitypes.Account](ctx, c, request, err)
}

// RemoveUser removes an account.
func (c *Client) RemoveUser(ctx context.Context, id int64) error {
	request, err := wire.NewRemoveUserRequest(c.base(), id, nil)
	return c.sendEmpty(ctx, request, err)
}
