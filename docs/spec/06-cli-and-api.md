# 6. CLI & API

## 6.1 Binary & command names

One Go binary, `git-pages`, which can be invoked three ways:

| Invocation        | How it works                                                                                                 | Where it's used                                         |
| ----------------- | ------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------- |
| `git pages <cmd>` | git runs any `git-<name>` executable on `PATH` as the subcommand `git <name>`                                | **Canonical form** in docs and for humans               |
| `gp <cmd>`        | Optional short name: a symlink to the same binary. The binary ignores `argv[0]`, so `gp` behaves identically | Interactive shorthand                                   |
| `git-pages <cmd>` | Direct call, with no `git` needed on the machine                                                             | CI scripts, Docker entrypoint, environments without git |

`gp` notes:

- The install script creates the `gp` symlink next to `git-pages`, **unless** `gp` already resolves to something else (e.g. PARI/GP's `gp`). In that case it skips the symlink and prints a warning.
- A shell alias such as oh-my-zsh's `alias gp='git push'` (git plugin) silently shadows the binary. `git pages doctor` detects this and suggests `unalias gp` or a different alias.
- Distro, Homebrew and OCI packages ship only `git-pages`. Users can opt in with `git pages alias install` (creates the symlink, with the same conflict checks) or by adding a shell alias themselves.

Help: git rewrites `git pages --help` to `git help pages`, which opens the man page `git-pages(1)`. Releases therefore ship a generated man page. `git pages help [<cmd>]` and `gp --help` always print the built-in help.

Distribution:

- static binaries (linux/darwin/windows, amd64/arm64), plus the man page
- OCI image `ghcr.io/<org>/git-pages`: the server (distroless, nonroot, no shell; entrypoint `git-pages`, default command `server`)
- OCI image `ghcr.io/<org>/git-pages-cli`: a CI image (Alpine with `sh`, `git`, CA certs, and `git-pages` on `PATH`). GitLab CI jobs need a shell to run `script:`, so the distroless image can't be used there.
- an install script (installs `git-pages`, the man page, and optionally `gp`)

`git pages server` runs the server. `git-pages server backup <dir>` writes a consistent snapshot (SQLite `VACUUM INTO` + deployments). It runs inside the server container and is called by the infrastructure script `./gp-infra backup`. All _administration_ (invites, users, namespaces, projects) goes through the CLI on the admin's machine via the API; there are no server-local admin commands. `git-pages healthcheck` probes `/healthz`, for container `HEALTHCHECK` in images without curl. Everything else is the CLI. All examples in this spec use `git pages …`, except CI scripts, which call `git-pages …` directly.

Global flags: `--server <url>` (env `GIT_PAGES_SERVER`; defaults to the server of the most recent login), `--json` (machine-readable output), `-q/--quiet`.

## 6.2 CI commands

| Command                     | Description                                                                                                                                   |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `git pages deploy <dir>`    | Auto-detects the target from the CI env: production on a push to a branch, preview on a PR/MR pipeline. Prints the URL and writes CI outputs. |
| `git pages deploy --delete` | Deletes this PR's preview (for PR-close jobs). Alias: `git pages preview delete` with no args, inside CI.                                     |

`deploy` flags:

| Flag                             | Default               | Meaning                                                                                             |
| -------------------------------- | --------------------- | --------------------------------------------------------------------------------------------------- |
| `--production` / `--preview <n>` | auto                  | Force the target. The server still enforces the rules in [3.3](03-deployments.md#33-authorization). |
| `--config <path>`                | `./git-pages.yml`     | Repo config path.                                                                                   |
| `--comment` / `--no-comment`     | auto                  | Upsert the preview comment (default on for previews when a forge token is available).               |
| `--token <t>`                    | env `GIT_PAGES_TOKEN` | Use a deploy token instead of a CI identity token.                                                  |
| `--audience <a>`                 | server URL            | OIDC audience to request.                                                                           |

CI detection and outputs:

| CI                    | Detected by                         | Identity token                                        | Outputs                                                                 |
| --------------------- | ----------------------------------- | ----------------------------------------------------- | ----------------------------------------------------------------------- |
| GitHub Actions        | `GITHUB_ACTIONS`                    | requested via `ACTIONS_ID_TOKEN_REQUEST_URL`/`_TOKEN` | `url`, `project`, `environment` to `$GITHUB_OUTPUT`, plus a job summary |
| Forgejo/Gitea Actions | `GITEA_ACTIONS` / `FORGEJO_ACTIONS` | same mechanism, if the instance supports it           | same as GitHub                                                          |
| GitLab CI             | `GITLAB_CI`                         | `$GIT_PAGES_ID_TOKEN` (declared via `id_tokens:`)     | `GIT_PAGES_URL` etc. in `git-pages.env` (dotenv report)                 |
| Woodpecker / other    | `CI_SYSTEM_NAME` / `CI`             | — (deploy token)                                      | stdout                                                                  |

## 6.3 Human commands

| Command                                                                                                                                       | Who                                                     |
| --------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------- |
| `git pages login [--forge <host>] [--invite <code>]`, `logout`, `whoami`                                                                      | anyone                                                  |
| `git pages tui` (full-screen terminal UI over the commands below; see below the table)                                                        | anyone (logged in)                                      |
| `git pages doctor` (checks PATH, `gp` shadowing, man page, server reachability, login) · `git pages alias install` (creates the `gp` symlink) | anyone (local only)                                     |
| `git pages invite create [--expires 7d] [--admin]` · `invite list` · `invite revoke <id>`                                                     | admin                                                   |
| `git pages user list` · `user promote/demote/remove <id>`                                                                                     | admin                                                   |
| `git pages namespace list` · `namespace enable <host>/<path>` · `namespace disable <host>/<path> [--delete-projects]`                         | see [2.3](02-accounts-and-permissions.md#23-namespaces) |
| `git pages project list` · `project show <name>`                                                                                              | repo read                                               |
| `git pages project set <name> --production-branch <b>`                                                                                        | repo admin                                              |
| `git pages project delete <name>`                                                                                                             | repo admin                                              |
| `git pages preview list <project>` · `preview delete <project> <n>`                                                                           | repo read / write                                       |
| `git pages deployment list <project>` · `rollback <project> [<deployment-id>]`                                                                | repo read / write                                       |
| `git pages token create <host>/<repo-path> [--allow-production] [--expires 365d]` · `token list <project>` · `token revoke <id>`              | repo admin                                              |
| `git pages domain status <project>` · `domain recheck <project>`                                                                              | repo read / admin                                       |

`<project>` accepts either the project name (`docs-acme`) or the repo path (`github.com/acme/docs`).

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

- Top level tabs: Projects, Namespaces, and for admins Invites and Users.
- `enter` on a project opens its tabs: Overview, Deployments, Previews, Tokens, Domain.
- Actions are the commands above, keyed per screen and shown in the footer:
  - Overview: `b` production branch, `D` delete project.
  - Deployments: `R` rollback to the selected production deployment.
  - Previews: `d` delete.
  - Tokens: `n` new previews-only token, `N` new token that can also deploy production, `d` revoke.
  - Domain: `c` check DNS now.
  - Namespaces: `n` enable, `d` disable.
  - Invites: `n` member invite, `A` admin invite, `d` revoke.
  - Users: `p` promote, `m` demote, `D` remove.
- Destructive actions ask for confirmation. New tokens and invite commands are shown once, in a
  dialog.
- Navigation: `tab`/`←`/`→`/`1`–`9` switch tabs, `/` filters the rows, `o` opens the selected URL in
  the browser, `r` reloads, `esc` goes back, `?` lists the keys, `q` quits.
- The TUI only shows what the API returns for the caller. The server enforces permissions as for any
  other client.

## 6.4 HTTP API (`/api/v1`, JSON)

Auth: `Authorization: Bearer <session token | CI identity token | deploy token>`. Errors look like `{ "error": { "code": "name_taken", "message": "…", "hint": "…" } }`.

| Method & path                                                                                      | Auth                                        | Purpose                                                                                                 |
| -------------------------------------------------------------------------------------------------- | ------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| `POST /deployments`                                                                                | CI token / deploy token                     | Multipart: `meta` (JSON) + `archive` (tar.gz). Returns `{ url, project, environment, deployment_id }`.  |
| `DELETE /projects/{p}/previews/{n}`                                                                | CI token (same PR) / deploy token / session | Delete a preview. With a CI or deploy token, `{p}` may be `_` (the token's repository).                 |
| `GET /projects` · `GET /projects/{p}` · `PATCH /projects/{p}` · `DELETE /projects/{p}`             | session                                     | Project management.                                                                                     |
| `GET /projects/{p}/deployments` · `POST /projects/{p}/rollback`                                    | session                                     | History, rollback.                                                                                      |
| `GET /projects/{p}/previews`                                                                       | session                                     | List previews.                                                                                          |
| `GET/POST /projects/{p}/tokens` · `DELETE /tokens/{id}`                                            | session                                     | Deploy tokens.                                                                                          |
| `GET /projects/{p}/domain` · `POST /projects/{p}/domain/recheck`                                   | session                                     | Domain status (DNS records to create), recheck DNS.                                                     |
| `GET/POST /namespaces` · `DELETE /namespaces/{host}/{path}`                                        | session                                     | Namespaces.                                                                                             |
| `GET/POST /invites` · `DELETE /invites/{id}`                                                       | session (admin)                             | Invites.                                                                                                |
| `GET /users` · `PATCH/DELETE /users/{id}`                                                          | session (admin)                             | Accounts.                                                                                               |
| `GET /me`                                                                                          | session                                     | Current account and forge identities.                                                                   |
| `POST /auth/device` · `POST /auth/poll` · `GET /auth/{forge}/start` · `GET /auth/{forge}/callback` | — (session: link an identity)               | Login flows (below).                                                                                    |
| `POST /auth/logout`                                                                                | session                                     | Revoke the session.                                                                                     |
| `GET /forges` · `GET /server`                                                                      | —                                           | Configured forges (login/OIDC support); `public_url`, `base_domain`, OIDC audience, version, unclaimed. |
| `GET /healthz`                                                                                     | —                                           | Liveness.                                                                                               |

`{p}` is a project name or `<host>/<owner>/<repo>`, path-escaped as one segment (`github.com%2Facme%2Fdocs`). Token management also accepts a repository that has no project yet.

**Login.** `POST /auth/device {forge, invite, mode}` starts a login and returns either a device code (`mode: device`: `verification_uri`, `user_code`) or a `browser_url` (`/auth/{forge}/start?req=…`, a PKCE authorization-code flow ending at `/auth/{forge}/callback`). `forge` may be omitted when exactly one forge has login configured. The CLI then polls `POST /auth/poll {request_id}`; for device logins, the server polls the forge at most once per interval. Sent with a session token, the login links the new forge identity to that account. Sessions are never read from cookies.

Internal listener only: `GET /tls/ask?domain=…`, `GET /metrics` (Prometheus, later).

The API is the full surface a future web UI would need. No UI-only endpoints are planned.
