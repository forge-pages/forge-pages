# 6. CLI & API

## 6.1 Binary & command names

One Go binary, `git-pages`, which can be invoked three ways:

| Invocation | How it works | Where it's used |
|---|---|---|
| `git pages <cmd>` | git runs any `git-<name>` executable on `PATH` as the subcommand `git <name>` | **Canonical form** in docs and for humans |
| `gp <cmd>` | Optional short name: a symlink to the same binary. The binary ignores `argv[0]`, so `gp` behaves identically | Interactive shorthand |
| `git-pages <cmd>` | Direct call, with no `git` needed on the machine | CI scripts, Docker entrypoint, environments without git |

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

`git pages server` runs the server. `git-pages server backup <dir>` writes a consistent snapshot (SQLite `VACUUM INTO` + deployments). It runs inside the server container and is called by the infrastructure script `./gp-infra backup`. All *administration* (invites, users, namespaces, projects) goes through the CLI on the admin's machine via the API; there are no server-local admin commands. `git-pages healthcheck` probes `/healthz`, for container `HEALTHCHECK` in images without curl. Everything else is the CLI. All examples in this spec use `git pages …`, except CI scripts, which call `git-pages …` directly.

Global flags: `--server <url>` (env `GIT_PAGES_SERVER`; defaults to the server of the most recent login), `--json` (machine-readable output), `-q/--quiet`.

## 6.2 CI commands

| Command | Description |
|---|---|
| `git pages deploy <dir>` | Auto-detects the target from the CI env: production on a push to a branch, preview on a PR/MR pipeline. Prints the URL and writes CI outputs. |
| `git pages deploy --delete` | Deletes this PR's preview (for PR-close jobs). Alias: `git pages preview delete` with no args, inside CI. |

`deploy` flags:

| Flag | Default | Meaning |
|---|---|---|
| `--production` / `--preview <n>` | auto | Force the target. The server still enforces the rules in [3.3](03-deployments.md#33-authorization). |
| `--config <path>` | `./git-pages.yml` | Repo config path. |
| `--comment` / `--no-comment` | auto | Upsert the preview comment (default on for previews when a forge token is available). |
| `--token <t>` | env `GIT_PAGES_TOKEN` | Use a deploy token instead of a CI identity token. |
| `--audience <a>` | server URL | OIDC audience to request. |

CI detection and outputs:

| CI | Detected by | Identity token | Outputs |
|---|---|---|---|
| GitHub Actions | `GITHUB_ACTIONS` | requested via `ACTIONS_ID_TOKEN_REQUEST_URL`/`_TOKEN` | `url`, `project`, `environment` to `$GITHUB_OUTPUT`, plus a job summary |
| Forgejo/Gitea Actions | `GITEA_ACTIONS` / `FORGEJO_ACTIONS` | same mechanism, if the instance supports it | same as GitHub |
| GitLab CI | `GITLAB_CI` | `$GIT_PAGES_ID_TOKEN` (declared via `id_tokens:`) | `GIT_PAGES_URL` etc. in `git-pages.env` (dotenv report) |
| Woodpecker / other | `CI_SYSTEM_NAME` / `CI` | — (deploy token) | stdout |

## 6.3 Human commands

| Command | Who |
|---|---|
| `git pages login [--forge <host>] [--invite <code>]`, `logout`, `whoami` | anyone |
| `git pages doctor` (checks PATH, `gp` shadowing, man page, server reachability, login) · `git pages alias install` (creates the `gp` symlink) | anyone (local only) |
| `git pages invite create [--expires 7d] [--admin]` · `invite list` · `invite revoke <id>` | admin |
| `git pages user list` · `user promote/demote/remove <id>` | admin |
| `git pages namespace list` · `namespace enable <host>/<path>` · `namespace disable <host>/<path> [--delete-projects]` | see [2.3](02-accounts-and-permissions.md#23-namespaces) |
| `git pages project list` · `project show <name>` | repo read |
| `git pages project set <name> --production-branch <b>` | repo admin |
| `git pages project delete <name>` | repo admin |
| `git pages preview list <project>` · `preview delete <project> <n>` | repo read / write |
| `git pages deployment list <project>` · `rollback <project> [<deployment-id>]` | repo read / write |
| `git pages token create <host>/<repo-path> [--allow-production] [--expires 365d]` · `token list <project>` · `token revoke <id>` | repo admin |
| `git pages domain status <project>` · `domain recheck <project>` | repo read / admin |

`<project>` accepts either the project name (`docs-acme`) or the repo path (`github.com/acme/docs`).

## 6.4 HTTP API (`/api/v1`, JSON)

Auth: `Authorization: Bearer <session token | CI identity token | deploy token>`. Errors look like `{ "error": { "code": "name_taken", "message": "…", "hint": "…" } }`.

| Method & path | Auth | Purpose |
|---|---|---|
| `POST /deployments` | CI token / deploy token | Multipart: `meta` (JSON) + `archive` (tar.gz). Returns `{ url, project, environment, deployment_id }`. |
| `DELETE /projects/{p}/previews/{n}` | CI token (same PR) / deploy token / session | Delete a preview. |
| `GET /projects` · `GET /projects/{p}` · `PATCH /projects/{p}` · `DELETE /projects/{p}` | session | Project management. |
| `GET /projects/{p}/deployments` · `POST /projects/{p}/rollback` | session | History, rollback. |
| `GET /projects/{p}/previews` | session | List previews. |
| `GET/POST /projects/{p}/tokens` · `DELETE /tokens/{id}` | session | Deploy tokens. |
| `POST /projects/{p}/domain/recheck` | session | Recheck DNS. |
| `GET/POST /namespaces` · `DELETE /namespaces/{host}/{path}` | session | Namespaces. |
| `GET/POST /invites` · `DELETE /invites/{id}` | session (admin) | Invites. |
| `GET /users` · `PATCH/DELETE /users/{id}` | session (admin) | Accounts. |
| `GET /me` | session | Current account and forge identities. |
| `POST /auth/device` · `POST /auth/poll` · `GET /auth/{forge}/start` · `GET /auth/{forge}/callback` | — | Login flows. |
| `GET /healthz` | — | Liveness. |

Internal listener only: `GET /tls/ask?domain=…`, `GET /metrics` (Prometheus, later).

The API is the full surface a future web UI would need. No UI-only endpoints are planned.
