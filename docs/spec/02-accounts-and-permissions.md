# 2. Accounts & permissions

Core principle: **forge-pages accounts decide which namespaces may use this server. The forge decides who may do what with each repository.** See [ADR-0002](../adr/0002-forge-derived-permissions.md).

## 2.1 Accounts

- An account represents a person. It has a role: `admin` or `member`.
- Accounts have **no password**. Logging in always goes through a linked forge identity.
- An account may link **several forge identities** (e.g. a github.com user and a self-hosted Forgejo user). A forge identity belongs to at most one account.
- Identities are stored by **immutable forge user ID**, with the username kept only for display (it's refreshed on login).

### Bootstrap: first login wins

If the server has no accounts, the first successful `git pages login` creates an **admin** account ([ADR-0008](../adr/0008-first-login-becomes-admin.md)).

- Until that happens, the server logs a prominent warning on startup and every 10 minutes: `server is unclaimed: the next login becomes admin`.
- Operators are advised to claim the server before exposing it publicly.

### Invites

- Admins create invites with `git pages invite create [--expires 7d] [--admin]`. The server returns a code, which the admin hands over out-of-band (chat, email by hand…). The server sends no email.
- Invites are single-use and expire (default 7 days). Admins can list and revoke them.
- A new person redeems an invite with `git pages login --invite <code>`. Login without a valid invite fails for unknown forge identities.
- An existing account links another forge identity with `git pages login --forge <host>` while logged in.

### Admin operations

- `git pages user list`, `user promote <id>`, `user demote <id>`, `user remove <id>`.
- Removing an account unlinks its forge identities, revokes its sessions and **revokes every deploy token it created**. Namespaces it enabled **stay enabled** (see 2.3).
- The last admin cannot be demoted or removed.

## 2.2 Login (human CLI)

`git pages login --server https://pages.example.com [--forge github.com] [--invite CODE]`

- If the forge supports it, the server uses the **OAuth 2.0 device authorization grant**: the CLI prints a code and URL, and the user approves on the forge. Supported by GitHub (device flow must be enabled in the OAuth app) and GitLab ≥ 17.1.
- Otherwise (Forgejo, Gitea, older GitLab) it falls back to **browser login**. The CLI opens `https://pages.example.com/auth/<forge>/start?req=<id>`, the server runs authorization code + PKCE with the forge, shows a minimal "you can close this tab" page, and the CLI polls the server until the request completes.
- The server then issues its own **session token** (opaque, revocable, default lifetime 90 days). The CLI stores it in `~/.config/forge-pages/credentials.json` (mode 0600), keyed by server URL.
- The server stores the user's **forge OAuth token** (and refresh token), encrypted at rest. It uses it only for live permission checks and namespace verification, never to write to the forge.
- OAuth scopes are minimal and read-only where the forge allows: user identity, org/group membership, repository permission lookup.

## 2.3 Namespaces

A namespace is a forge user or organization/group, stored as `(forge host, immutable namespace ID)` plus its current path for display.

| How a namespace becomes enabled                             | Verification                                                                                                                               |
| ----------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| **Personal**: automatically when a forge identity is linked | The login itself proves it                                                                                                                 |
| **Org/group**: `git pages namespace enable github.com/acme` | Live forge API check that the caller is **owner/admin** of the org (GitHub org owner, GitLab group Owner or Maintainer, Forgejo org owner) |

- An enabled namespace stays enabled even if the enabling account is removed. It belongs to the server, not to an account.
- **Disabling**: an admin, or any account that is _currently_ an owner/admin of the namespace on the forge, can run `git pages namespace disable <ns>`. Disabling blocks new deploys; existing sites keep serving until deleted (`--delete-projects` removes them).
- **GitLab subgroups**: enabling a group covers its subgroups by matching the `namespace_path` prefix. If the forge can no longer verify the parent group's path, deployments from that exact namespace still match by immutable ID. A group owner can re-enable the namespace to restore verification for subgroups. See the rename caveat in [Security](08-security.md).

## 2.4 Projects and permissions

Projects have **no owner inside forge-pages**. Each human action is authorized by asking the forge, live, what the caller's permission on the project's repository is. Results are cached for 60 seconds.

| Action                                                                     | Required forge permission on the repo                   |
| -------------------------------------------------------------------------- | ------------------------------------------------------- |
| `project list` / `project show`, `preview list`                            | read                                                    |
| `preview delete`, `rollback`                                               | write (push)                                            |
| `project set --production-branch`, `token create/revoke`, `domain recheck` | admin (GitHub admin, GitLab Maintainer+, Forgejo admin) |
| `project delete`                                                           | admin                                                   |
| any action                                                                 | server **admin** (override)                             |

Sharing between forge-pages accounts therefore needs no extra feature. If two people both have accounts and both have push access to `acme/docs` on the forge, both can manage it.

CI deploys are authorized separately, by the CI identity token or deploy token (see [Deployments](03-deployments.md)).
