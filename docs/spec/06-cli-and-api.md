# 6. CLI & API

## 6.1 Binary & command names

All three commands run the same program.

| Invocation          | Where it's used                                        |
| ------------------- | ------------------------------------------------------ |
| `forge-pages <cmd>` | Direct invocation, CI scripts, and Docker entrypoint   |
| `fp <cmd>`          | Interactive shorthand                                  |
| `git pages <cmd>`   | Git runs the `git-pages` executable on its search path |

The install script creates `git-pages` and `fp` aliases beside `forge-pages`. It warns if another program already uses either name. If you built only the main binary, run `forge-pages alias install` to add both aliases. Run `forge-pages doctor` to check the installation and detect a shell alias that shadows `fp`.

Git opens the `git-pages(1)` man page for `git pages --help`. It links to `forge-pages(1)`. Use `git pages help [<cmd>]` or `fp --help` for built-in help.

Distribution:

- CLI release archives for Linux, macOS and Windows on amd64 and arm64, with all three executable names and the man pages
- server release archives (`forge-pages-server`) for Linux and macOS on amd64 and arm64
- OCI image `ghcr.io/<org>/forge-pages`: the server (distroless, nonroot, no shell; entrypoint `forge-pages-server`)
- OCI image `ghcr.io/<org>/forge-pages-cli`: a CI image (Alpine with `sh`, `git`, CA certs, and `forge-pages` on `PATH`). GitLab CI jobs need a shell to run `script:`, so the distroless image can't be used there.
- an install script for Linux and macOS with `--no-fp` to skip the short name

The server has its own binary, `forge-pages-server`. Invoke it without a subcommand to start the server.

- `forge-pages-server backup <dir>` writes a consistent snapshot of SQLite, deployment files and durable TLS state. The infrastructure script `./fp-infra backup` runs it in a server container.
- `forge-pages-server restore --check <snapshot-dir>` verifies a snapshot without writing anything and works while the server is running.
- `forge-pages-server restore <snapshot-dir>` restores the database, deployment files and any TLS state and clears upload staging. Stop the server before restoring.
- `forge-pages-server healthcheck` probes `/healthz` on the private listener for the container health check.

Admins manage accounts, invites, namespaces and projects through the CLI on their machines via the API. Examples in this spec use `git pages …`, except CI scripts, which call `forge-pages …` directly.

Global flags: `--server <url>` (env `FORGE_PAGES_SERVER`; defaults to the server of the most recent login), `--json` (machine-readable output), `-q/--quiet`.

## 6.2 CI commands

| Command                     | Description                                                                                                                                   |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `git pages deploy <dir>`    | Auto-detects the target from the CI env: production on a push to a branch, preview on a PR/MR pipeline. Prints the URL and writes CI outputs. |
| `git pages deploy --delete` | Deletes this PR's preview (for PR-close jobs). Alias: `git pages preview delete` with no args, inside CI.                                     |

`deploy` flags:

| Flag                             | Default                 | Meaning                                                                                             |
| -------------------------------- | ----------------------- | --------------------------------------------------------------------------------------------------- |
| `--production` / `--preview <n>` | auto                    | Force the target. The server still enforces the rules in [3.3](03-deployments.md#33-authorization). |
| `--config <path>`                | `./forge-pages.yml`     | Repo config path.                                                                                   |
| `--comment` / `--no-comment`     | auto                    | Upsert the preview comment (default on for previews when a forge token is available).               |
| `--token <t>`                    | env `FORGE_PAGES_TOKEN` | Use a project token instead of a CI identity token.                                                 |
| `--audience <a>`                 | server URL              | OIDC audience to request.                                                                           |

CI detection and outputs:

| CI                    | Detected by                         | Identity token                                        | Outputs                                                                 |
| --------------------- | ----------------------------------- | ----------------------------------------------------- | ----------------------------------------------------------------------- |
| GitHub Actions        | `GITHUB_ACTIONS`                    | requested via `ACTIONS_ID_TOKEN_REQUEST_URL`/`_TOKEN` | `url`, `project`, `environment` to `$GITHUB_OUTPUT`, plus a job summary |
| Forgejo/Gitea Actions | `GITEA_ACTIONS` / `FORGEJO_ACTIONS` | same mechanism, if the instance supports it           | same as GitHub                                                          |
| GitLab CI             | `GITLAB_CI`                         | `$FORGE_PAGES_ID_TOKEN` (declared via `id_tokens:`)   | `FORGE_PAGES_URL` etc. in `forge-pages.env` (dotenv report)             |
| Woodpecker / other    | `CI_SYSTEM_NAME` / `CI`             | — (project token)                                     | stdout                                                                  |

## 6.3 Human commands

| Command                                                                                                                                                                                                                                                                                                                                                          | Who                                                     |
| ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------- |
| `git pages session list` · `session revoke <id>` · `session revoke-others`                                                                                                                                                                                                                                                                                       | signed-in account                                       |
| `git pages user revoke-sessions <id>` · `user impact <id>` (removal preview)                                                                                                                                                                                                                                                                                     | instance admin                                          |
| `git pages login [--forge <host>] [--invite <code>]`, `logout`, `whoami` · `link [--forge <host>]` · `unlink <host>/<username>`                                                                                                                                                                                                                                  | anyone                                                  |
| `git pages tui` (full-screen terminal UI over the commands below; see below the table)                                                                                                                                                                                                                                                                           | anyone (logged in)                                      |
| `git pages doctor` (checks PATH, `fp` shadowing, man page, server reachability, login) · `git pages alias install` (creates the `fp` symlink)                                                                                                                                                                                                                    | anyone (local only)                                     |
| `git pages invite create [--expires 7d] [--admin]` · `invite list` · `invite revoke <id>`                                                                                                                                                                                                                                                                        | admin                                                   |
| `git pages user list` · `user promote/demote/remove <id>` · `user rename <id> <name>`                                                                                                                                                                                                                                                                            | admin                                                   |
| `git pages namespace list` · `namespace enable <host>/<path> [--identity <host>/<username>]` (joins if already enabled) · `namespace leave <host>/<path>` · `namespace impact <host>/<path>` · `namespace disable <host>/<path> [--delete-projects]` · `namespace member list <host>/<path>` · `namespace member remove <host>/<path> <host>/<username>` (admin) | see [2.3](02-accounts-and-permissions.md#23-namespaces) |
| `git pages project list` · `project show <name>` · `project access <name>`                                                                                                                                                                                                                                                                                       | repo read                                               |
| `git pages project create <host>/<owner>/<repo> [--name <n>] [--production-branch <b>] [--production-access <mode>] [--preview-access <mode>]`                                                                                                                                                                                                                   | repo admin                                              |
| `git pages project set <name> [--production-branch <b>] [--production-access <mode>] [--preview-access <mode>]`                                                                                                                                                                                                                                                  | repo admin                                              |
| `git pages project delete <name>`                                                                                                                                                                                                                                                                                                                                | repo admin                                              |
| `git pages preview list <project>` · `preview delete <project> <n>` · `preview set <project> <n> --access <mode>`                                                                                                                                                                                                                                                | repo read / write                                       |
| `git pages deployment list <project>` · `deployment show <project> <id>` · `rollback <project> [<deployment-id>]`                                                                                                                                                                                                                                                | repo read / write                                       |
| `git pages token create <host>/<repo-path> [--scope <scope>]... [--preview <n>] [--expires 365d]` · `token list <project>` · `token revoke <id>`                                                                                                                                                                                                                 | repo admin                                              |
| `git pages domain status <project>` · `domain recheck <project> [domain]`                                                                                                                                                                                                                                                                                        | repo read / admin                                       |

`<project>` accepts either the project name (`docs`) or the repo path (`github.com/acme/docs`).

**Missing arguments.** On an interactive terminal, a command whose positional argument is missing
(`git pages project show`, `preview delete`, `token revoke`, …) shows a filterable picker filled from
the server: the caller's projects (only those they can write or administer, where the command needs
that), then that project's previews, deployments or tokens, or invites, users or namespaces. When
there is nothing to choose from, the command fails with `nothing_to_select`. Without a terminal
(stdin and stderr not both TTYs), with `--json`, or in CI (`CI` set or a CI system detected), there
is never a prompt: the command fails with `missing_argument`, naming the argument and printing the
usage line. Free-form arguments with nothing to list (`namespace enable <host>/<path>`) always fail
this way.

**Terminal UI.** `git pages tui` (alias `ui`) is a full-screen view over the same API, for a logged-in
user on an interactive terminal (otherwise it fails with `not_a_terminal`):

- Top level tabs: Projects, Namespaces, for admins Invites, Users and TLS, then Account (your forge identities), Sessions and Repositories.
- `enter` on a project opens its tabs: Overview, Deployments, Previews, Tokens, Domains.
- Actions are the commands above, keyed per screen and shown in the footer:
  - Projects: `n` registers a project by discovery or manual path.
  - Repositories: discovered repositories with their registration state. `n` registers the selected one or a manual path, `f` filters by forge, namespace or eligibility, `e` enables the selected repository's namespace after a confirmation.
  - Overview shows production and preview TLS status and expiry, and production and preview access with their source and warnings. `b` production branch, `a` production access, `v` preview access, `D` delete project (type its name).
  - Deployments: `R` rolls back to the selected production deployment after comparing it with the live one.
  - Previews show each preview's access. `a` sets the selected preview's access, `A` any PR number's (also before it deploys), `d` delete.
  - Tokens: `n` new project token (scopes, optional PR, description), `d` revoke.
  - Domains show DNS, TLS state and expiry. `c` checks DNS, `enter` opens details and instance admins can retry TLS with `r`.
  - TLS (instance admins only) lists all certificates. `enter` shows details and `r` retries the selected name.
  - Namespaces: `n` enable or join (prefilled with the forge host when there's one; asks which identity joins when you have several on that forge), `x` leave, `d` disable, `D` disable and delete its projects (lists the projects you can see, then asks you to type the namespace). The list shows member counts and `⚠ no members`; `enter` lists the members with `⚠ no longer owner` and `⚠ unverified` flags, where admins remove one with `D`.
  - Invites: `n` member invite, `A` admin invite, `d` revoke.
  - Users: `p` promote, `m` demote, `e` rename, `x` revoke all sessions, `D` remove (shows the removal impact, then asks you to type the account name). `enter` lists the removal impact. Each account shows its personal namespaces.
  - Sessions: your sessions with client, current marker and times. `d` revokes the selected one, `D` all others.
  - Account: `n` link an identity (shows the device code or opens the browser, then waits; `esc` cancels), `d` unlink.
- Destructive actions ask for confirmation. Deleting a project, a namespace with its projects or an account requires typing its name. New tokens, generated passwords and invite commands are
  shown once, in a dialog. Passwords are typed without echo and asked twice; an empty one is generated.
- Navigation: `tab`/`←`/`→`/`1`–`9` switch tabs, `/` searches, `[` and `]` change pages, `o` opens the selected URL in
  the browser, `r` reloads (only `ctrl+r` where `r` retries TLS), `esc` goes back, `?` lists the keys, `q` quits.
- The TUI only shows what the API returns for the caller. The server enforces permissions as for any
  other client.

## 6.4 HTTP API (`/api/v1`, JSON)

Use `Authorization: Bearer <session token | CI identity token | project token>` or a [management cookie](08-security.md) on human operations. Explicit Authorization takes precedence. Errors look like `{ "error": { "code": "name_taken", "message": "…", "hint": "…" } }`.

| Method & path                                                                                                                  | Auth                                         | Purpose                                                                                                                                                                                |
| ------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `POST /deployments`                                                                                                            | CI token / project token                     | Multipart: `meta` (JSON) + `archive` (tar.gz). Returns `{ url, project, environment, deployment_id }`, or [progress events](#deploy-progress) first.                                   |
| `DELETE /projects/{p}/previews/{n}`                                                                                            | CI token (same PR) / project token / session | Delete a preview. With a CI or project token, `{p}` may be `_` (the token's repository).                                                                                               |
| `GET/POST /projects` · `GET /projects/{p}` · `PATCH /projects/{p}` · `DELETE /projects/{p}`                                    | session                                      | Project management.                                                                                                                                                                    |
| `GET /projects/{p}/deployments` · `POST /projects/{p}/rollback`                                                                | session                                      | History, rollback.                                                                                                                                                                     |
| `GET /projects/{p}/previews`                                                                                                   | session                                      | List previews.                                                                                                                                                                         |
| `GET/POST /projects/{p}/tokens` · `DELETE /tokens/{id}`                                                                        | session                                      | Project tokens.                                                                                                                                                                        |
| `GET /projects/{p}/domain` · `POST /projects/{p}/domain/recheck`                                                               | session                                      | Custom domains and their status (DNS records still needed), plus the server IPs A/AAAA records must point at; recheck DNS of all domains, or of one (`{"domain": …}`).                 |
| `GET/POST /namespaces` · `DELETE /namespaces/{host}/{path}` · `DELETE /memberships/{host}/{path}[?identity={host}/{username}]` | session                                      | Namespaces with member counts. `POST` enables or joins (`result`: `enabled`, `joined`, `already_member`). Deleting a membership leaves; with `identity`, an admin removes that member. |
| `GET /tls`                                                                                                                     | session (admin)                              | Desired certificate names, readiness, expiry, last sanitized failure and health.                                                                                                       |
| `POST /tls/retry`                                                                                                              | session (admin)                              | Request reconciliation of one desired name via `{"hostname":"*.docs.pages.example.com"}`.                                                                                              |
| `GET/POST /invites` · `DELETE /invites/{id}`                                                                                   | session (admin)                              | Invites, with the creator's and redeemer's names.                                                                                                                                      |
| `GET /users` · `PATCH/DELETE /users/{id}`                                                                                      | session (admin)                              | Accounts; `PATCH` sets `role`, `name` or both.                                                                                                                                         |
| `GET /me` · `DELETE /me/identities/{id}`                                                                                       | session                                      | Current account and forge identities; unlink one of your own.                                                                                                                          |
| `POST /auth/device` · `POST /auth/poll` · `GET /auth/{forge}/start` · `GET /auth/{forge}/callback`                             | — (session: link an identity)                | Login flows (below).                                                                                                                                                                   |
| `POST /auth/logout`                                                                                                            | session                                      | Revoke the session.                                                                                                                                                                    |
| `GET /forges` · `GET /server`                                                                                                  | —                                            | Configured forges (login/OIDC support); `public_url`, `base_domain`, OIDC audience, version, unclaimed.                                                                                |
| `GET /healthz`                                                                                                                 | —                                            | Liveness.                                                                                                                                                                              |

`{p}` is a project name or `<host>/<owner>/<repo>`, path-escaped as one segment (`github.com%2Facme%2Fdocs`). Token management also accepts a repository that has no project yet.

**Login.** `POST /auth/device {forge, invite, mode}` starts a login and returns either a device code (`mode: device`: `verification_uri`, `user_code`) or a `browser_url` for the PKCE authorization-code flow. `forge` may be omitted when exactly one forge has login configured. The CLI polls `POST /auth/poll {request_id}` with the ID from the start response. Device logins poll the forge at most once per interval. Browser logins return `confirmation_required` after OAuth, then require the code shown in the browser as `confirmation_code` in the poll body. Starting the login with a session token links the new forge identity to that account. The finished poll returns `linked: true` and the account instead of issuing a new session. CLI device and poll endpoints ignore management cookies. Dashboard OAuth completes directly in the initiating browser.

### Deploy progress

A deploy that has to wait for TLS can stream its progress. The CLI asks for it with `Accept: application/x-ndjson`.

- The server streams only if it has to wait. Errors before that point, such as failed authorization or a bad archive, keep their HTTP status and the usual error body. A deploy that doesn't wait returns its normal `201` response.
- The stream starts with status `200` and has one JSON object per line. `{"progress": {"stage": "dns", "message": "…"}}` reports a step. The stages are `dns`, `certificate` and `activating`. The server repeats the current step every 15 seconds, so the connection stays active and CI doesn't look stuck.
- The last line is either `{"result": {…}}`, with the normal response fields, or `{"error": {…}}`. The CLI treats a stream without a last line as a failed deploy.
- A client that doesn't ask for a stream gets the single JSON response after the wait.

### Private listener

The private listener provides local TLS diagnostics for `./fp-infra tls status` even when the public API lacks a certificate. Keep container liveness separate from coverage health.

### Certificate operations

- `git pages project show <project>` reports production and preview readiness, including when a preview wildcard has never been requested. `git pages domain status <project>` reports DNS verification separately from TLS status, expiry and sanitized failure details. Extend their existing read APIs and JSON output.
- `git pages tls status [--json]` lists the instance inventory. Show provisioning, ready and failed states, the next attempt time, DNS conflicts, plus renewal warnings even if a certificate remains valid. Each certificate names why the server needs it (`kind`: `server`, `previews` or `domain`) and, for previews and custom domains, the `project` it is for. Only instance admins see the inventory, so the project is never shown to anyone who couldn't see it.
- `git pages tls retry [hostname]` uses the existing interactive argument picker when omitted, with failed and pending names first. Require an explicit name without a terminal or with JSON output. Quote wildcard arguments in shells. Reject unknown names. A healthy name returns its status without forced issuance. A retry skips the server's own backoff and starts an attempt now, but still honors CA limits and retry times.
- Both instance commands require a human instance-admin session. TUI actions use the same API and authorization. Never expose private keys, provider secrets or raw ACME payloads.

The CLI, TUI and dashboard share [pagination, session operations, discovery and capabilities](13-api-contract.md). The viewer uses separate authentication routes.

## Access management

See [protection](11-protection.md) for permissions and [examples](../guides/protection.md) for usage.

- Set production and preview defaults at project registration or with `git pages project set <project> --production-access <mode>` or `--preview-access <mode>`. Use `git pages preview set <project> <n> --access <mode>` even before the first PR deployment. Accept `inherit`, `public`, `private` and `password`.
- For one password target at a time, prompt twice without echo, read via `--password-stdin` or use `--generate-password`. Reject conflicting sources and plaintext arguments. Setting password again rotates it. The TUI supports all operations, including inheritance, generation, rotation, scope selection and PR restrictions.
- Session-authenticated project registration and project updates accept policies. Provide a session-authenticated PR policy update independent of deployments. Validate mode, input and permission before committing. Expose configured mode, effective mode and source in list, show, TUI and JSON responses. Never return hashes. Warn for public environments backed by private repositories.
- Token creation accepts repeatable `--scope`, optional `--preview <n>` and existing description, expiry and quiet options. API creation accepts a scope list and optional PR number. Show both on listing. Preserve predeployment creation and admin checks. Remove the production boolean and reject obsolete requests explicitly.
- Deployment responses supply the effective mode for CI comments without granting policy management. Keep viewer state, sign-in and logout endpoints separate from management sessions.
