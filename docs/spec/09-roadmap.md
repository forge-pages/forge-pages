# 9. Roadmap & open questions

## v1 scope

- [ ] `git pages server`: config loading, SQLite schema + migrations, HTTP serving by host
- [ ] OIDC verification for GitHub (.com + GHES), GitLab (.com + self-managed), Forgejo/Gitea (where supported)
- [ ] Deploy tokens (repo-scoped, previews-only default)
- [ ] Accounts: first-login admin, invites, forge OAuth login (device flow + browser fallback), multiple forge identities
- [ ] Namespaces: personal auto-enable, org/group enable with owner/admin check, disable
- [ ] Forge-derived permission checks with caching
- [ ] Deploy pipeline: upload, safe extraction, atomic activation, retention, rollback
- [ ] Project naming: `<repo>-<owner>`, binding, `name:` override
- [ ] Previews `pr-<n>`, explicit delete, TTL GC
- [ ] Custom domains with DNS verification + `/tls/ask`
- [ ] Serving: clean URLs, SPA fallback, custom 404, redirects, headers
- [ ] CLI: CI auto-detection, outputs, sticky preview comments (GitHub, GitLab, Forgejo)
- [ ] GitHub/Forgejo composite action, GitLab CI/CD component
- [ ] OCI image, release binaries, reference Caddyfile + docker-compose
- [ ] CLI naming: `git pages` subcommand, optional `gp` symlink with conflict checks, man page `git-pages(1)`, `doctor` / `alias install`
- [ ] Docs: operator guide, per-forge setup guides (OAuth app creation), security notes

## Later

- **Web UI**: read-only status page first, a dashboard maybe. The API already covers everything.
- **Private sites**: viewer login via forge OAuth + repo read check.
- **S3-compatible storage**, file deduplication across deployments.
- **HA**: Postgres + shared storage, multiple nodes.
- Email invites.
- Branch previews and named previews.
- Per-namespace quotas, Prometheus metrics, deploy audit log.
- Precompressed assets (`.br`/`.gz`).
- Multiple custom domains per project, `www` ↔ apex redirects.
- Bot-based comments / GitHub App (if CI-token comments prove limiting).

## Resolved questions

| # | Question | Decision |
|---|---|---|
| 1 | Forgejo/Gitea Actions OIDC | **Forgejo ≥ 15** issues CI identity tokens when a workflow or job sets `enable-openid-connect: true`. These use the same `ACTIONS_ID_TOKEN_REQUEST_URL`/`_TOKEN` mechanism as GitHub. The issuer is `<instance>/api/actions`, there's a `repository_id` claim, and for repos that enabled Actions after Forgejo 16 the `sub` contains owner and repo IDs (`owner-<id>/repo-<id>`). **Gitea** documents GitHub-format tokens with `permissions: id-token: write` only in its *next* (unreleased) docs, so treat it as version-dependent. Older instances use deploy tokens. The exact claim names (owner ID) are verified against a real token in milestone M1 (see the [implementation plan](../IMPLEMENTATION-PLAN.md)). |
| 2 | Device flow support | **GitHub**: yes (must be enabled in the OAuth app settings). **GitLab**: yes, from 17.1. **Forgejo/Gitea**: no; their OAuth2 provider only supports authorization code (+PKCE), so they use the browser login fallback. |
| 3 | GitLab subgroups | Match on **`namespace_path`**. A token matches an enabled GitLab namespace if its `namespace_path` equals the namespace path or starts with `<path>/`. |
| 4 | GitLab MR number | **Trust the CLI.** Same-project scope is accepted. |
| 5 | Preview certificate volume | **Accepted.** Per-preview on-demand certificates, with Caddy's ZeroSSL fallback. |
| 6 | Wildcard DNS for two-level hosts | **Accepted.** One `*.pages.example.com` record. Documented per provider as issues come up. |
| 7 | Account removal | Deploy tokens **created by a removed account are revoked**. |
| 8 | Name | **git-pages**, final. |
| 9 | Web UI | **No web UI** for now. |

## Open questions

None currently.
