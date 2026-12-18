# forge-pages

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
