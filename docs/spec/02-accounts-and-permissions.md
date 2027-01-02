# 2. Accounts & permissions

Core principle: **forge-pages accounts decide which namespaces may use this server. The forge decides who may do what with each repository.** See [ADR-0002](../adr/0002-forge-derived-permissions.md).

## 2.1 Accounts

- An account represents a person. It has a role: `admin` or `member`, and a display **name**. The name starts as the forge username of the first login; admins can change it (`git pages user rename <id> <name>`, up to 64 characters, not unique), and later logins never overwrite it. Accounts are always shown by name, e.g. who created and who redeemed an invite.
- Accounts have **no password**. Logging in always goes through a linked forge identity.
- An account may link **several forge identities**: on different forges (a github.com user and a self-hosted Forgejo user) or on the same one (a personal and a work GitHub user). A forge identity belongs to at most one account. With several identities on a forge, the account may do what **any** of them may do there (2.3, 2.4).
- Identities are stored by **immutable forge user ID**, with the username kept only for display (it's refreshed on login).

### Bootstrap: first management login wins

If the server has no accounts, the first successful dashboard or CLI management login creates an **admin** account ([ADR-0008](../adr/0008-first-login-becomes-admin.md)).

- Until that happens, the server logs a prominent warning on startup and every 10 minutes: `server is unclaimed: the next login becomes admin`.
- Operators are advised to claim the server before exposing it publicly.

### Invites

- Admins create invites with `git pages invite create [--expires 7d] [--admin]`. The server returns a code, which the admin hands over out-of-band (chat, email by hand…). The server sends no email. With the dashboard enabled, the invite also carries a `browser_url` (`<public URL>/login#invite=<code>`), and the CLI and TUI show it next to the login command.
- Invites are single-use and expire (default 7 days). Admins can list and revoke them.
- A new person redeems an invite through a browser invite link or `git pages login --invite <code>`. Login without a valid invite fails for unknown forge identities.
- An existing account links another forge identity with `git pages link [--forge <host>]` (or `git pages login` while logged in). Linking keeps the current session. To link a second user of the same forge, sign in to the forge as that user when the browser opens (sign out there first, or use a private window).
- `git pages unlink <host>/<username>` unlinks one of your own identities: you can no longer log in with it, it no longer counts for your permissions, its personal namespace is disabled, and its memberships end, which can orphan an org (2.3). The last identity can't be unlinked (`last_identity`). Admins can't unlink other people's identities; they remove the account instead.

### Admin operations

- `git pages user list`, `user promote <id>`, `user demote <id>`, `user rename <id> <name>`, `user remove <id>`.
- Removing an account unlinks its forge identities, revokes its sessions and **revokes every project token it created**. As with unlinking, its identities' personal namespaces are disabled and their memberships end. Orgs it enabled **stay enabled**, possibly orphaned (see 2.3).
- The last admin cannot be demoted or removed.

### Management sessions

CLI and browser logins issue independent sessions with the same absolute `sessions.ttl`. Linking an identity preserves the current session. Activity updates last use without extending expiry. Keep one session across browser tabs. The TUI uses the CLI credential. Logout revokes only the current session. Signing out of or revoking the last session discards the account's forge tokens (2.2), also when a refresh of them is in progress. Expiry keeps them, because project tokens of private repositories and the path checks of private GitLab groups still need them.

Account holders can list and revoke their own sessions or sign out everywhere else. Admins may revoke all sessions of another account without seeing its session list. Revoking sessions leaves project tokens intact, but once no session is left those of private repositories stop working until their creator signs in again. Before removal, show a read-only impact preview with authorized details and aggregate effects. Recheck permissions and last-admin protection at execution.

## 2.2 Login (human CLI)

`git pages login --server https://pages.example.com [--forge github.com] [--invite CODE]`

- If the forge supports it, the server uses the **OAuth 2.0 device authorization grant**: the CLI prints a code and URL, and the user approves on the forge. Supported by GitHub (device flow must be enabled in the OAuth app) and GitLab ≥ 17.1.
- Otherwise (Forgejo, Gitea, older GitLab) it uses **browser login** with OAuth authorization code and PKCE. The browser shows a one-time confirmation code after forge authorization. Paste it into the terminal that started the login to create the session or link the identity. The browser URL and the CLI polling credential are separate.
- The server then issues its own **session token** (opaque, revocable, default lifetime 90 days). The CLI stores it in `~/.config/forge-pages/credentials.json` (mode 0600), keyed by server URL.
- The server stores the user's **forge OAuth token** (and refresh token), encrypted at rest, per identity. It uses these credentials for repository discovery, live permission checks and namespace verification. It never writes to the forge. Logging out of an account's last session, or revoking it, discards the tokens of all its identities; each identity gets a token back when you log in (or link) with it again. When an identity without a token might have granted an action, the action fails with `forge_token_missing` instead of `forbidden`.
- OAuth scopes are minimal and read-only where the forge allows: user identity, org/group membership, repository discovery and permission lookup.

## 2.3 Namespaces

A namespace is a forge user or organization/group, stored as `(forge host, immutable namespace ID)` plus its current path for display. An enabled namespace exists **once per server** and is shared. Its **members** are the forge identities that proved on the forge that they own it ([ADR-0009](../adr/0009-namespace-membership.md)).

| How a namespace becomes enabled                             | Verification                                                                                                                               |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| **Personal**: automatically when a forge identity is linked | The login itself proves it. Its only possible member is that identity.                                                                     |
| **Org/group**: `git pages namespace enable github.com/acme` | Live forge API check that the caller is **owner/admin** of the org (GitHub org owner, GitLab group Owner or Maintainer, Forgejo org owner) |

### Members

- `namespace enable` on a namespace that's already enabled **joins** it, after the same owner/admin check. Each of your identities on that forge that passes the check becomes a member, or only the one named with `--identity <host>/<username>`. There's no admin override: nobody, the operator included, enables or joins an org without proving ownership on the forge.
- Membership grants **no power over projects**. Those are authorized per repo by the forge (2.4). Members are who can vouch for the namespace on this server, and their tokens are used for background checks such as the daily GitLab path check.
- Namespace lists show each namespace's member count. `git pages namespace member list <ns>` (and the member views of the TUI and dashboard) shows the members by account name and identity, e.g. `alice (github.com/alice-work)`. A member that no longer verifies as owner/admin on the forge is flagged `⚠ no longer owner` (live check, cached 60 seconds). A member whose token is missing, or whose check failed, is flagged `⚠ unverified`.
- `git pages namespace leave <ns>` ends your identities' memberships (`not_member` if none of them is one). Personal namespaces can't be left (`personal_namespace`); disable them instead. Admins can remove any member: `git pages namespace member remove <ns> <host>/<username>`.
- `enabled_by` records the first account that enabled the namespace, for display only. Joining doesn't change it.

### Losing members

- A **personal** namespace that loses its member (its identity is unlinked, its account removed, or an admin removes the member) is **disabled**.
- An **org/group** that loses its last member, by `leave`, unlink, `member remove` or account removal, becomes **orphaned**. It stays enabled and keeps deploying, it belongs to the server rather than to an account, and namespace lists show `⚠ no members`. Background checks fall back to anonymous access, which suspends path matching for private GitLab groups until an owner joins. An admin decides whether to disable it.

### Disabling

- An admin, or any account that is _currently_ an owner/admin of the namespace on the forge, can run `git pages namespace disable <ns>`. Disabling blocks new deploys. Existing sites keep serving until deleted (`--delete-projects` removes those whose repo is currently in the namespace, see 2.4). The server looks each repository up on the forge with your identities, for the impact preview and again before deleting. A project whose repository moved away stays, and so does one whose repository an owner can't find there. A server admin may not see every repository, so for them the last known namespace counts where the forge gives no answer.
- **GitLab subgroups**: enabling a group covers its subgroups by matching the `namespace_path` prefix. If the forge can no longer verify the parent group's path, deployments from that exact namespace still match by immutable ID. A group owner can re-enable (join) the namespace to restore verification for subgroups. See the rename caveat in [Security](08-security.md).

## 2.4 Projects and permissions

Projects have **no owner inside forge-pages**. Each human action is authorized by asking the forge, live, what the caller's permission on the project's repository is: with several identities on the forge, the highest of theirs. Results are cached for 60 seconds, and dropped when an identity is linked or unlinked. Only reads use the cache: a write always asks again about its own repository.

| Action                                                                     | Required forge permission on the repo                   |
| -------------------------------------------------------------------------- | ------------------------------------------------------- |
| `project list` / `project show`, `preview list`                            | read                                                    |
| `preview delete`, `rollback`, `deployment files` / `deployment download`   | write (push)                                            |
| `project set --production-branch`, `token create/revoke`, `domain recheck` | admin (GitHub admin, GitLab Maintainer+, Forgejo admin) |
| `project delete`                                                           | admin                                                   |
| any action                                                                 | server **admin** (override)                             |

Repository readers can see TLS readiness for their project's production host, previews and custom domains. Only an authenticated instance administrator can list the entire certificate inventory or retry TLS provisioning, including through the TUI. Repository admin rights allow DNS rechecks but confer no TLS retry privileges. CI identities and project tokens cannot use these administrative endpoints.

A project follows its repository across renames and transfers. A project token can follow a rename within its original namespace. Deployments and preview deletions check current ownership by repository ID on each use. [Protected site reads](11-protection.md#115-project-tokens) may reuse a successful check for up to 60 seconds. A transfer requires a new token. For private repositories the token creator needs a usable linked forge login with repository access. If the destination namespace is disabled, deploys are rejected and the existing site keeps serving at its current project name.

Rotate old tokens for repositories transferred before these checks were introduced. Earlier releases could rewrite the stored owner, so the server cannot reconstruct the original binding during upgrade.

Sharing between forge-pages accounts therefore needs no extra feature. If two people both have accounts and both have push access to `acme/docs` on the forge, both can manage it.

CI deploys are authorized separately, by the CI identity token or project token (see [Deployments](03-deployments.md)).

## 2.5 Viewer access

[Protection](11-protection.md) separates viewing from management. Use a combined repository access result with ordinary permission and explicit read evidence. Preserve management checks across linked identities. Resolve private viewing with the selected viewer identity only. A server admin override applies to policy management only. Read shows access, write manages a PR override and admin manages project defaults, production and tokens.
