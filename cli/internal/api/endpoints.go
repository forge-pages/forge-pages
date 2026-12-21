package api

import (
	"context"
	"net/http"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// ---- server ----

// ServerInfo describes the server; it needs no login.
func (c *Client) ServerInfo(ctx context.Context) (apitypes.ServerInfo, error) {
	return get[apitypes.ServerInfo](ctx, c, apitypes.ServerPath)
}

// Forges lists the configured forges; it needs no login.
func (c *Client) Forges(ctx context.Context) ([]apitypes.Forge, error) {
	return get[[]apitypes.Forge](ctx, c, apitypes.ForgesPath)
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
	return call[apitypes.LoginStart](ctx, c, http.MethodPost, apitypes.LoginStartPath, req)
}

// PollLogin asks for a login's state.
func (c *Client) PollLogin(ctx context.Context, req apitypes.LoginPollRequest) (apitypes.LoginPoll, error) {
	return call[apitypes.LoginPoll](ctx, c, http.MethodPost, apitypes.LoginPollPath, req)
}

// Logout revokes the session.
func (c *Client) Logout(ctx context.Context) error {
	return c.Do(ctx, http.MethodPost, apitypes.LogoutPath, nil, nil)
}

// Me is the logged-in account with its identities.
func (c *Client) Me(ctx context.Context) (apitypes.Me, error) {
	return get[apitypes.Me](ctx, c, apitypes.MePath)
}

// UnlinkIdentity unlinks one of your identities.
func (c *Client) UnlinkIdentity(ctx context.Context, id int64) (apitypes.Identity, error) {
	return call[apitypes.Identity](ctx, c, http.MethodDelete, apitypes.MeIdentityPath(id), nil)
}

// ---- projects ----

// Projects lists the projects you can read.
func (c *Client) Projects(ctx context.Context) ([]apitypes.Project, error) {
	return get[[]apitypes.Project](ctx, c, apitypes.ProjectsPath)
}

// Project gets a project by name or <host>/<owner>/<repo>.
func (c *Client) Project(ctx context.Context, ref string) (apitypes.Project, error) {
	return get[apitypes.Project](ctx, c, apitypes.ProjectPath(ref))
}

// PatchProject changes a project's settings. The result holds passwords the server generated, once.
func (c *Client) PatchProject(ctx context.Context, ref string, patch apitypes.ProjectPatch) (apitypes.ProjectWriteResult, error) {
	return call[apitypes.ProjectWriteResult](ctx, c, http.MethodPatch, apitypes.ProjectPath(ref), patch)
}

// CreateProject registers a repository's project before its first deploy.
func (c *Client) CreateProject(ctx context.Context, req apitypes.ProjectCreateRequest) (apitypes.ProjectWriteResult, error) {
	return call[apitypes.ProjectWriteResult](ctx, c, http.MethodPost, apitypes.ProjectsPath, req)
}

// Access is a project's access configuration, including PR overrides set before their first deploy.
func (c *Client) Access(ctx context.Context, ref string) (apitypes.ProjectAccess, error) {
	return get[apitypes.ProjectAccess](ctx, c, apitypes.ProjectAccessPath(ref))
}

// SetProductionAccess sets production's access (repo admins).
func (c *Client) SetProductionAccess(ctx context.Context, ref string, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	return call[apitypes.AccessResult](ctx, c, http.MethodPut, apitypes.ProjectProductionAccessPath(ref), u)
}

// SetPreviewDefaultAccess sets the access previews inherit (repo admins).
func (c *Client) SetPreviewDefaultAccess(ctx context.Context, ref string, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	return call[apitypes.AccessResult](ctx, c, http.MethodPut, apitypes.ProjectPreviewDefaultAccessPath(ref), u)
}

// PreviewAccess is one PR's access, also before its first deploy.
func (c *Client) PreviewAccess(ctx context.Context, ref string, n int64) (apitypes.PreviewAccess, error) {
	return get[apitypes.PreviewAccess](ctx, c, apitypes.ProjectPreviewAccessPath(ref, n))
}

// SetPreviewAccess sets one PR's access (repo writers), also before its first deploy.
func (c *Client) SetPreviewAccess(ctx context.Context, ref string, n int64, u apitypes.AccessUpdate) (apitypes.AccessResult, error) {
	return call[apitypes.AccessResult](ctx, c, http.MethodPut, apitypes.ProjectPreviewAccessPath(ref, n), u)
}

// DeleteProject deletes a project with its deployments, previews and project tokens.
func (c *Client) DeleteProject(ctx context.Context, ref string) error {
	return c.Do(ctx, http.MethodDelete, apitypes.ProjectPath(ref), nil, nil)
}

// Deployments lists a project's retained deployments.
func (c *Client) Deployments(ctx context.Context, ref string) ([]apitypes.Deployment, error) {
	return get[[]apitypes.Deployment](ctx, c, apitypes.ProjectDeploymentsPath(ref))
}

// Rollback reactivates production deployment id (0: the previous one).
func (c *Client) Rollback(ctx context.Context, ref string, id int64) (apitypes.RollbackResult, error) {
	return call[apitypes.RollbackResult](ctx, c, http.MethodPost, apitypes.ProjectRollbackPath(ref), apitypes.RollbackRequest{DeploymentID: id})
}

// Previews lists a project's previews.
func (c *Client) Previews(ctx context.Context, ref string) ([]apitypes.Preview, error) {
	return get[[]apitypes.Preview](ctx, c, apitypes.ProjectPreviewsPath(ref))
}

// DeletePreview deletes pull/merge request n's preview. CI callers pass
// apitypes.CurrentRepoProject as ref.
func (c *Client) DeletePreview(ctx context.Context, ref string, n int64) (apitypes.PreviewDeleted, error) {
	return call[apitypes.PreviewDeleted](ctx, c, http.MethodDelete, apitypes.ProjectPreviewPath(ref, n), nil)
}

// Tokens lists a repository's project tokens.
func (c *Client) Tokens(ctx context.Context, ref string) ([]apitypes.ProjectToken, error) {
	return get[[]apitypes.ProjectToken](ctx, c, apitypes.ProjectTokensPath(ref))
}

// CreateToken creates a project token; the result holds the secret, shown only once.
func (c *Client) CreateToken(ctx context.Context, ref string, req apitypes.TokenCreateRequest) (apitypes.ProjectToken, error) {
	return call[apitypes.ProjectToken](ctx, c, http.MethodPost, apitypes.ProjectTokensPath(ref), req)
}

// RevokeToken revokes a project token.
func (c *Client) RevokeToken(ctx context.Context, id int64) error {
	return c.Do(ctx, http.MethodDelete, apitypes.TokenPath(id), nil, nil)
}

// Domain lists the project's custom domains and their verification state.
func (c *Client) Domain(ctx context.Context, ref string) (apitypes.DomainStatus, error) {
	return get[apitypes.DomainStatus](ctx, c, apitypes.ProjectDomainPath(ref))
}

// RecheckDomain checks the DNS of one custom domain now, or of all of them when domain is empty.
func (c *Client) RecheckDomain(ctx context.Context, ref, domain string) (apitypes.DomainStatus, error) {
	return call[apitypes.DomainStatus](ctx, c, http.MethodPost, apitypes.ProjectDomainRecheckPath(ref), apitypes.DomainRecheckRequest{Domain: domain})
}

// ---- namespaces ----

// Namespaces lists the enabled namespaces with their members.
func (c *Client) Namespaces(ctx context.Context) ([]apitypes.Namespace, error) {
	return get[[]apitypes.Namespace](ctx, c, apitypes.NamespacesPath)
}

// EnableNamespace enables a namespace, or joins it when it's enabled already.
func (c *Client) EnableNamespace(ctx context.Context, ns string) (apitypes.Namespace, error) {
	return call[apitypes.Namespace](ctx, c, http.MethodPost, apitypes.NamespacesPath, apitypes.NamespaceEnableRequest{Namespace: ns})
}

// DisableNamespace disables a namespace, deleting its projects too with deleteProjects.
func (c *Client) DisableNamespace(ctx context.Context, ns string, deleteProjects bool) (apitypes.NamespaceDisabled, error) {
	return call[apitypes.NamespaceDisabled](ctx, c, http.MethodDelete, apitypes.NamespacePath(ns, deleteProjects), nil)
}

// LeaveNamespace ends your identities' membership of a namespace.
func (c *Client) LeaveNamespace(ctx context.Context, ns string) (apitypes.MembershipChange, error) {
	return call[apitypes.MembershipChange](ctx, c, http.MethodDelete, apitypes.MembershipPath(ns), nil)
}

// RemoveMember removes a member identity from a namespace (admins).
func (c *Client) RemoveMember(ctx context.Context, ns, identity string) (apitypes.MembershipChange, error) {
	return call[apitypes.MembershipChange](ctx, c, http.MethodDelete, apitypes.MemberPath(ns, identity), nil)
}

// ---- certificates (admins) ----

// TLS lists the certificates the server manages.
func (c *Client) TLS(ctx context.Context) (apitypes.TLSInventory, error) {
	return get[apitypes.TLSInventory](ctx, c, apitypes.TLSPath)
}

// RetryTLS tries to provision one certificate now; a healthy one just returns its status.
func (c *Client) RetryTLS(ctx context.Context, hostname string) (apitypes.TLSStatus, error) {
	return call[apitypes.TLSStatus](ctx, c, http.MethodPost, apitypes.TLSRetryPath, apitypes.TLSRetryRequest{Hostname: hostname})
}

// ---- invites and users (admins) ----

// Invites lists the invites.
func (c *Client) Invites(ctx context.Context) ([]apitypes.Invite, error) {
	return get[[]apitypes.Invite](ctx, c, apitypes.InvitesPath)
}

// CreateInvite creates an invite; the result holds its code, shown only once.
func (c *Client) CreateInvite(ctx context.Context, req apitypes.InviteCreateRequest) (apitypes.Invite, error) {
	return call[apitypes.Invite](ctx, c, http.MethodPost, apitypes.InvitesPath, req)
}

// RevokeInvite revokes an invite.
func (c *Client) RevokeInvite(ctx context.Context, id int64) error {
	return c.Do(ctx, http.MethodDelete, apitypes.InvitePath(id), nil, nil)
}

// Users lists the accounts with their identities.
func (c *Client) Users(ctx context.Context) ([]apitypes.User, error) {
	return get[[]apitypes.User](ctx, c, apitypes.UsersPath)
}

// PatchUser changes an account's role or name.
func (c *Client) PatchUser(ctx context.Context, id int64, patch apitypes.UserPatch) (apitypes.Account, error) {
	return call[apitypes.Account](ctx, c, http.MethodPatch, apitypes.UserPath(id), patch)
}

// RemoveUser removes an account.
func (c *Client) RemoveUser(ctx context.Context, id int64) error {
	return c.Do(ctx, http.MethodDelete, apitypes.UserPath(id), nil, nil)
}
