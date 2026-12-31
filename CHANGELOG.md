# forge-pages

## 0.9.0

### Minor Changes

- 566f2b8: Browse the files of every retained deployment in the dashboard, the terminal UI and the CLI. This needs write permission on the repository.

  - **Dashboard.** "Browse files" on a deployment opens its folders. Text and images show a preview, and every file can be downloaded. HTML is shown as source and never runs.
  - **Terminal UI.** A deployment has a Files tab. `enter` opens a folder, `esc` goes back and `d` downloads a file to the current directory.
  - **CLI.** `git pages deployment files <project> <id> [<folder>]` lists a folder. `git pages deployment download <project> <id> <file>` saves a file. `--output` chooses where, `-` writes to stdout and `--force` replaces an existing file.
  - **API.** New operations `GET /projects/{p}/deployments/{id}/files` and `…/files/content`. Deployments have the capability `view_files`, and the detail of an active one has `site_url`.

  Writers and server admins see the files of protected sites without the site's password or sign-in. What the server keeps doesn't change: the newest three production deployments (`production.keep_deployments`) and the latest one of each preview.

### Patch Changes

- e343ad9: The dashboard and the viewer sign-in load their icons as separate files.

## 0.8.0

### Minor Changes

- 73854b3: Forge Pages now serves HTTP/3 by default alongside HTTP/1.1 and HTTP/2 when it manages TLS. Allow the UDP port from `public_url` (default 443) through the firewall for every domain and forward it to the HTTPS listener. The production helper publishes this port automatically. For TCP only, set `tls.http3: false` and run `./fp-infra start` to remove the UDP mapping.

## 0.7.0

### Minor Changes

- 81bd926: The dashboard, terminal UI and CLI link to the forge: repositories, organizations, groups and users, branches, tags, commits, and pull and merge requests.

  - **CI runs.** Deployments made with a CI identity token now record their run, workflow and who triggered them, and link to all three. Deployments from before the upgrade and those made with a project token don't have this. Everyone who can read the repository sees the username.
  - **Dashboard.** `PR 42` now opens the pull request. "Open preview" opens the site. The command palette can open a project's repository.
  - **Terminal UI.** `enter` on a deployment shows its details. `o` opens the selected row's main link, which on Deployments is the CI run, and `g` lists all of them. When no browser opens, for example over SSH, a dialog shows the URL.
  - **CLI.** `project show` and `deployment show` print the links and the CI details. In `deployment show`, "Triggered by" and "CI subject" replace the creator after the date.
  - **API.** New fields `links` on projects and deployments, `ci` on deployments, `pull_request_url` on previews and project tokens, `forge_url` on namespaces, members, identities and repositories, and `namespace_url` on repositories.

  **Operators:** links use each forge's `url` from `server.yml`. Set it to an address that browsers can reach. The upgrade adds a database column automatically.

## 0.6.0

### Minor Changes

- 87d4ba8: Manage projects, accounts, protected environments and namespaces in the embedded dashboard at the server's public URL. The dashboard is enabled by default. Set `web.enabled: false` or `FORGE_PAGES_WEB_ENABLED=false` to keep CLI-only management and the text landing page. Browser sign-in uses the configured forge OAuth app and callback and the same session lifetime as the CLI. Browser and CLI sessions can be listed and revoked independently with `git pages session list`, `session revoke <id>` and `session revoke-others`. Each names its client, such as "Chrome 143 on desktop" or "forge-pages CLI v0.6.0".

  The TUI gains repository discovery and registration, session management, account removal impact and identity selection when joining a namespace. Deleting a project, a namespace with its projects or an account in the TUI requires typing its name. Changing access in the TUI now confirms what changes, including when a private repository's site becomes public. Changing the access of a public site from a private repository returns the same warning as registering it, and so does reading the access of a preview. New CLI commands: `namespace show`, `namespace member list`, `namespace impact`, `namespace enable --identity`, `deployment show` and `user impact`. `user remove` and `namespace disable --delete-projects` show what they affect before asking. `invite create` also prints the browser invite link when the dashboard is enabled, and `tls status` names the project each certificate is for. `project list` filters with `--forge`, `--namespace` and `--access`. `session revoke`, `user revoke-sessions` and `deployment show` offer a list when the argument is missing. The TUI runs one action at a time, asks before closing a dialog with a secret and lets you choose how long a new token or invite is valid.

  The API adds `GET /api/v1/namespaces/<host>/<path>` for one namespace, `member` on namespaces (whether your account is one), `kind` and `project` on TLS certificates, a `hostname` filter on `GET /api/v1/tls`, `deployed=true` on a project's previews, and `default_access` on `GET /api/v1/server`. The OpenAPI contract lists every error code and has an example for each JSON response. Projects report `capabilities.manage_previews`. The `namespace` filter on projects includes nested GitLab groups. A namespace's `capabilities.delete` now matches who may disable it, including forge owners who aren't members. The dashboard is served on the host of `public_url` only. The base domain, if it is another host, shows the text landing page. The sign-in pages of protected sites use the same colors as the dashboard. An expired sign-out link no longer claims that you are signed out.

  One client address can start 30 dashboard and 30 CLI logins per minute, so a single client no longer blocks the logins of others. If the server runs behind a reverse proxy, list it in `access.trusted_proxies`. Otherwise all users share these limits.

  Disabling a namespace with `--delete-projects` now looks up where each repository is. Projects whose repository moved to another namespace are kept, and so are those whose repository a namespace owner can't find on the forge. A server admin can still delete these one by one.

  **Breaking API change: upgrade the server, CLI and every API client together.** Collection endpoints under `/api/v1` now return pages instead of arrays, for example `{"items": [...], "page": 1, "page_size": 25, "total": 112}`. `page_size` defaults to 25 and accepts up to 100. Namespace lists report `member_count` instead of nested members, which `GET /api/v1/memberships?namespace=<host>/<path>` returns. An older CLI or script fails against the new server, and the new CLI fails against an older server. There is no compatibility mode. `git pages … list --json` still prints every row, so scripts using the CLI keep working once the CLI is upgraded.

  Migrate HTTP clients that iterate over a list response to iterate over `items` and request further pages:

  ```sh
  page=1
  while :; do
    body=$(curl -fsS -H "Authorization: Bearer $TOKEN" "$SERVER/api/v1/projects?page=$page&page_size=100")
    echo "$body" | jq -r '.items[].name'
    [ $((page * 100)) -ge "$(echo "$body" | jq .total)" ] && break
    page=$((page + 1))
  done
  ```

  Back up the data directory before upgrading. See the [API migration](docs/spec/13-api-contract.md#132-lists) and the [operator guide](docs/guides/operator.md#dashboard-upgrade).

## 0.5.0

### Minor Changes

- a64a09a: Protect production and previews. Each environment is `public`, `private` (visitors sign in on the repository's forge and need explicit read access to the repository) or `password` (a shared password). Visitors need no forge-pages account. Production and previews are configured independently; a pull/merge request can have its own setting, also before it deploys:

  ```sh
  git pages project set docs --production-access public --preview-access private
  git pages preview set docs 42 --access password --generate-password
  git pages project create github.com/acme/docs --preview-access private   # before the first upload
  ```

  Passwords are prompted twice without echo, read with `--password-stdin`, or generated by the server as three words and shown once. Setting a password again rotates it and ends the sessions that used the old one. Three-word passphrases resist casual guessing only; prefer `private` for sensitive sites. `git pages project show`, `project list`, `project access`, `preview list` and the TUI show the configured and effective access and where it comes from, and warn about public environments of private repositories. Operators can default production or previews to `private` with the new `access:` server settings, and behind a reverse proxy list it in `access.trusted_proxies` so the sign-in limits count each visitor; both defaults stay `public`, so existing sites don't change on upgrade.

  The server now embeds a small sign-in page under `/auth/viewer/` (forge-pages branding, light and dark). It reuses the forges' existing OAuth apps and callback URL, so no new registration is needed. `/.forge-pages/logout` on a protected site signs out of that site or of all sites. Protected responses are never cached and carry `X-Robots-Tag: noindex`.

  **Breaking:** deploy tokens became project tokens with scopes. `git pages token create --allow-production` is removed; use `--scope preview:deploy --scope production:deploy`. New read scopes (`preview:read`, `production:read`) let automated tests fetch protected sites with `Authorization: Bearer`, sent only to the final serving hostname, and `--preview <n>` limits a token to one pull/merge request. Existing tokens keep their secrets and deploy rights (`preview:deploy`, plus `production:deploy` where production was allowed) and get no read access. API clients must send `scopes` instead of `allow_production`, which is now rejected in any form, even `false`. Update the CLI together with the server and change token-creating scripts before upgrading.

  Deploy results report the effective `access`; the GitHub/Forgejo action has a new `access` output, GitLab jobs get `FORGE_PAGES_ACCESS`, and the preview comment says how a protected preview is opened, never with a credential in it. Protection can't recall content that was public before: old downloads, caches and installed service workers may keep it. See the [protection guide](docs/guides/protection.md) and the [upgrade notes](docs/guides/operator.md#protection-upgrade).

## 0.4.0

### Minor Changes

- aea06dd: Forge Pages now terminates HTTPS and manages Let's Encrypt certificates directly. The first preview for a project provisions a wildcard certificate that later previews reuse. Deploys report progress while waiting for coverage. Administrators can inspect certificates and retry failed provisioning with `git pages tls`.

  Production upgrades require a maintenance window, Porkbun DNS credentials and a new setup step. Follow the [managed TLS upgrade guide](docs/guides/operator.md#first-upgrade-to-managed-tls) before updating. Local development with a `.localhost` base needs no DNS credentials.

## 0.3.0

### Minor Changes

- 3db188b: Projects can have several custom domains: `domains: [project.com, www.project.com, project.dev]` in `forge-pages.yml`. The first is the primary domain; the others redirect to it with a `302` once it's verified, and it becomes the production URL the server reports. Each domain is verified on its own, with its own TXT record. `domain:` still works as shorthand for one domain. New server setting `domains.max_per_project` (default 5). `git pages domain recheck <project> [domain]` checks one domain or all.

  **Breaking (API):** project and domain status responses return `domains: [...]` instead of `domain`. Update the CLI together with the server.

## 0.2.0

### Minor Changes

- 9bb16fc: Remove the `delete` input from the deploy action and the preview cleanup jobs
  from the GitHub and Forgejo workflow templates, so no preview token secret is
  needed. Previews expire after the server's preview TTL, or can be deleted with
  `git pages preview delete <project> <n>`. Remove `delete:` from workflows that
  use the action.
- bb73121: Retire the old `git-pages` configuration names. Update `GIT_PAGES_*` variables to `FORGE_PAGES_*`, rename the repository config to `forge-pages.yml`, and move the server config from `/etc/git-pages/server.yml` to `/etc/forge-pages/server.yml`. The CLI reads credentials from `$XDG_CONFIG_HOME/forge-pages`, and GitLab jobs write `forge-pages.env` only.

  Replace old `gps_` sessions and `gp_` deploy tokens. For custom domains still using `_git-pages` TXT records, use the record shown by `git pages domain status`. The `git pages` command remains available.

- ad219fd: Lower the default preview TTL from 30 to 14 days. Previews not updated for two
  weeks are now garbage-collected unless `previews.ttl` is set.
- bb73121: Add `forge-pages-server restore <snapshot-dir>` to restore the database and deployment files while the server is stopped. Use `restore --check` to verify a snapshot without changing it. The Compose helper uses these commands for `backup-restore` and `backup-verify`.

### Patch Changes

- ff1b9da: The compose stack's `server.yml` now holds every server setting, and `.env` only secrets plus the values Caddy and `fp-infra` read. `fp-infra setup` writes the base domain and public URL into `server.yml` instead of `.env`, and `server.example.yml` references the encryption key explicitly. Existing setups keep working unchanged; re-running `fp-infra setup` moves the domain into `server.yml`.

## 0.1.0

### Minor Changes

- 6d1be57: Show accounts by name everywhere: invite lists (CLI and TUI) now show who
  created and who redeemed each invite. Admins can rename accounts with
  `git pages user rename <id> <name>` or `e` on the TUI Users tab.

  Accounts can link several users of the same forge and may do what any of
  them may do. `git pages link` links another identity without replacing your
  session, `git pages unlink <host>/<username>` removes one of your own, and the
  TUI has an Account tab for both.

  The TUI Namespaces tab can also disable a namespace and delete its projects
  (`D`), and namespace lists show who enabled each one.

- f05fd14: Introduce the forge-pages server and CLI, with GitHub, GitLab, and Forgejo
  deployments, pull request previews, custom domains, and backup and restore.
  GitHub releases and GHCR images are published under the `forge-pages`
  organization.
- affd774: Enabled namespaces now have members: the forge identities that proved they own
  or administer them. Running `git pages namespace enable` on a namespace that's
  already enabled joins it, `git pages namespace leave` ends your membership, and
  admins can remove members with `git pages namespace member remove`. Namespace
  lists (CLI and TUI) show the members and warn when a namespace has none or a
  member is no longer an owner on the forge. "Enabled by" now always shows the
  first account that enabled a namespace.

  Unlinking an identity or removing an account disables its personal namespaces.

  Projects follow repository transfers between deploys, and project lists warn
  when a project's repository is in a namespace that isn't enabled. Deploy tokens
  follow too, so they can't deploy a transferred repository into a namespace that
  isn't enabled.

  **Breaking:** the database schema changed without a migration. Start from a
  fresh data directory.

- aee5042: The CLI now downloads from public GitHub releases. Install it with
  `curl -fsSL https://github.com/forge-pages/forge-pages/releases/latest/download/install.sh | sh`.
  The container images can be pulled without a registry login.

  **Breaking:** the deploy action's `download-token` input and `install.sh`'s
  `--github-cli` flag are removed. Drop `download-token` from your workflows.

- 453c1cd: New projects are named after their repository (`docs.pages.example.com`
  instead of `docs-acme.pages.example.com`). The owner is only appended when the
  short name is already taken or reserved. Existing projects keep their names.
- 37509a1: The server and the CLI are now separate binaries. `forge-pages` (also `git pages`
  and `fp`) is only the CLI and no longer contains any server code. The server is
  `forge-pages-server`, released as its own archives and in the
  `ghcr.io/forge-pages/forge-pages` image.

  **Breaking:** `forge-pages server`, `forge-pages server backup` and
  `forge-pages healthcheck` are now `forge-pages-server`,
  `forge-pages-server backup` and `forge-pages-server healthcheck`. The server
  image's entrypoint is `forge-pages-server` with no default command. If you pass
  `server` as the container command, remove it. The `infrastructure/` compose
  stack is updated to match.

### Patch Changes

- 0c6706d: `git pages --version` (or `-v`) prints the same line as `git pages version`.
- 878f87c: Fix `fp-infra update` stopping silently after the backup when the compose repo
  has only pre-release tags.
- 878f87c: The docker-compose and action mirrors are now tagged `vX.Y.Z`, like the main
  repository. The GitLab component keeps plain `X.Y.Z`, which its CI/CD catalog
  requires. `fp-infra update 1.2.3` still works and resolves to `v1.2.3`.
- 0c6706d: The install instructions and `fp-infra update` fall back to the newest
  pre-release tag when no stable release exists yet, instead of failing.
- a6e5066: Pin the Docker Compose configuration to the exact Forge Pages release image, including the version suffix for beta releases.
- abcab2d: Enforce production branch and merge request rules for GitLab CI, check repository ownership when issuing or using deploy tokens, and bound archive extraction and pending logins.

  Browser login now requires a confirmation code from the browser in the CLI or TUI. Upgrade the CLI with the server and restart pending logins. Existing sessions stay valid.

  New custom-domain claims require a unique TXT record in addition to DNS routing. Existing verified claims can keep their DNS records. Private-repository deploy tokens require a usable linked forge login for their creator. Create new tokens after transfers and rotate tokens for repositories transferred before this release.

- c3c4bdb: Re-release with no changes.

## 0.1.0-beta.4

### Patch Changes

- c3c4bdb: Re-release with no changes.

## 0.1.0-beta.3

### Minor Changes

- 453c1cd: New projects are named after their repository (`docs.pages.example.com`
  instead of `docs-acme.pages.example.com`). The owner is only appended when the
  short name is already taken or reserved. Existing projects keep their names.

### Patch Changes

- 0c6706d: `git pages --version` (or `-v`) prints the same line as `git pages version`.
- 0c6706d: The install instructions and `fp-infra update` fall back to the newest
  pre-release tag when no stable release exists yet, instead of failing.

## 0.1.0-beta.2

### Patch Changes

- a6e5066: Pin the Docker Compose configuration to the exact Forge Pages release image, including the version suffix for beta releases.

## 0.1.0-beta.1

### Minor Changes

- aee5042: The CLI now downloads from public GitHub releases. Install it with
  `curl -fsSL https://github.com/forge-pages/forge-pages/releases/latest/download/install.sh | sh`.
  The container images can be pulled without a registry login.

  **Breaking:** the deploy action's `download-token` input and `install.sh`'s
  `--github-cli` flag are removed. Drop `download-token` from your workflows.

### Patch Changes

- abcab2d: Enforce production branch and merge request rules for GitLab CI, check repository ownership when issuing or using deploy tokens, and bound archive extraction and pending logins.

  Browser login now requires a confirmation code from the browser in the CLI or TUI. Upgrade the CLI with the server and restart pending logins. Existing sessions stay valid.

  New custom-domain claims require a unique TXT record in addition to DNS routing. Existing verified claims can keep their DNS records. Private-repository deploy tokens require a usable linked forge login for their creator. Create new tokens after transfers and rotate tokens for repositories transferred before this release.

## 0.1.0-beta.0

### Minor Changes

- 6d1be57: Show accounts by name everywhere: invite lists (CLI and TUI) now show who
  created and who redeemed each invite. Admins can rename accounts with
  `git pages user rename <id> <name>` or `e` on the TUI Users tab.

  Accounts can link several users of the same forge and may do what any of
  them may do. `git pages link` links another identity without replacing your
  session, `git pages unlink <host>/<username>` removes one of your own, and the
  TUI has an Account tab for both.

  The TUI Namespaces tab can also disable a namespace and delete its projects
  (`D`), and namespace lists show who enabled each one.

- f05fd14: Introduce the forge-pages server and CLI, with GitHub, GitLab, and Forgejo
  deployments, pull request previews, custom domains, and backup and restore.
  GitHub releases and GHCR images are published under the `forge-pages`
  organization.
- affd774: Enabled namespaces now have members: the forge identities that proved they own
  or administer them. Running `git pages namespace enable` on a namespace that's
  already enabled joins it, `git pages namespace leave` ends your membership, and
  admins can remove members with `git pages namespace member remove`. Namespace
  lists (CLI and TUI) show the members and warn when a namespace has none or a
  member is no longer an owner on the forge. "Enabled by" now always shows the
  first account that enabled a namespace.

  Unlinking an identity or removing an account disables its personal namespaces.

  Projects follow repository transfers between deploys, and project lists warn
  when a project's repository is in a namespace that isn't enabled. Deploy tokens
  follow too, so they can't deploy a transferred repository into a namespace that
  isn't enabled.

  **Breaking:** the database schema changed without a migration. Start from a
  fresh data directory.

- 37509a1: The server and the CLI are now separate binaries. `forge-pages` (also `git pages`
  and `fp`) is only the CLI and no longer contains any server code. The server is
  `forge-pages-server`, released as its own archives and in the
  `ghcr.io/forge-pages/forge-pages` image.

  **Breaking:** `forge-pages server`, `forge-pages server backup` and
  `forge-pages healthcheck` are now `forge-pages-server`,
  `forge-pages-server backup` and `forge-pages-server healthcheck`. The server
  image's entrypoint is `forge-pages-server` with no default command. If you pass
  `server` as the container command, remove it. The `infrastructure/` compose
  stack is updated to match.
