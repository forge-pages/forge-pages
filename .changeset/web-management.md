---
"forge-pages": minor
---

Manage projects, accounts, protected environments and namespaces in the embedded dashboard at the server's public URL. The dashboard is enabled by default. Set `web.enabled: false` or `FORGE_PAGES_WEB_ENABLED=false` to keep CLI-only management and the text landing page. Browser sign-in uses the configured forge OAuth app and callback and the same session lifetime as the CLI. Browser and CLI sessions can be listed and revoked independently with `git pages session list`, `session revoke <id>` and `session revoke-others`. Each names its client, such as "Chrome 143 on desktop" or "forge-pages CLI v0.6.0".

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
