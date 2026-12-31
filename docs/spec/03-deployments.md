# 3. Deployments

## 3.1 Deploy flow

```
git pages deploy ./dist
  1. detect CI (GitHub / GitLab / Forgejo / Woodpecker / generic) from env vars
  2. obtain credentials: CI identity token (aud = server public URL) or FORGE_PAGES_TOKEN
  3. read repo config (forge-pages.yml at repo root, if present)
  4. decide target: production or preview pr-<n> (from CI context; server re-checks)
  5. tar + gzip the directory, stream POST /api/v1/deployments
  6. server: authenticate → authorize → extract to staging → validate
     → register if needed → ensure TLS → atomically activate → return URL
```

The request carries the archive plus metadata: target (`production` | `preview`), PR number, commit SHA, repo config (parsed by the CLI and validated again by the server).

## 3.2 Authentication

### CI identity token (preferred)

The server accepts a JWT only if all of these hold:

- `iss` matches a forge configured in the server config, and the signature verifies against that issuer's JWKS (cached, refreshed on unknown `kid`).
- `aud` equals the server's configured audience (default: `public_url`).
- `exp`/`nbf`/`iat` are valid, with a max token age of 10 minutes.

The server normalizes the claims to:

| Field           | GitHub Actions                                                                         | GitLab CI                                                                       | Forgejo Actions (≥ 15)                                                                                       |
| --------------- | -------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| issuer          | `https://token.actions.githubusercontent.com` (GHES: `https://<host>/_services/token`) | instance URL                                                                    | `<instance>/api/actions`                                                                                     |
| repo ID         | `repository_id`                                                                        | `project_id`                                                                    | `repository_id`                                                                                              |
| repo path       | `repository`                                                                           | `project_path`                                                                  | `repository`                                                                                                 |
| namespace match | `repository_owner_id`                                                                  | `namespace_path` (equal or prefix `<path>/`, covers subgroups)                  | owner ID from `repository_owner_id` if present, else from `sub` (`<owner>-<id>/<repo>-<id>`); verified in M1 |
| ref             | `ref`                                                                                  | `ref` + `ref_type`                                                              | `ref`                                                                                                        |
| PR number       | parsed from `ref` = `refs/pull/<n>/merge`                                              | not in token: CLI-supplied, only when `pipeline_source` = `merge_request_event` | parsed from `ref`, as on GitHub                                                                              |

The server also records the CI run of a deployment, from these claims:

| Field             | GitHub, Forgejo and Gitea Actions     | GitLab CI                       |
| ----------------- | ------------------------------------- | ------------------------------- |
| issuer, subject   | `iss`, `sub`                          | `iss`, `sub`                    |
| event             | `event_name`                          | `pipeline_source`               |
| run               | `run_id`, `run_number`, `run_attempt` | `pipeline_id`                   |
| workflow          | `workflow`                            | the file in `ci_config_ref_uri` |
| workflow file     | `workflow_ref`                        | `ci_config_ref_uri`             |
| workflow revision | `workflow_sha`                        | `ci_config_sha`                 |
| actor             | `actor`                               | `user_login`                    |

They are for display only and never decide what a job may deploy. A missing one never fails a deploy. Deployments with a project token, and those from before the server recorded runs, have none. The [links to the forge](13-api-contract.md#134-links-to-the-forge) are built from them.

Gitea is treated like Forgejo, but only on versions that issue GitHub-format tokens. Otherwise, use project tokens.

### Project token

- Created by a repo admin: `git pages token create github.com/acme/docs [--scope <scope>]... [--preview <n>] [--expires 365d]`. The token is shown once and stored hashed.
- Scoped to **one repository**. Default to `preview:deploy`. See [project token scopes](11-protection.md#115-project-tokens) for independent read and deployment permissions.
- Deployments and preview deletions check the repository's current owner by ID on each request. [Site reads](11-protection.md#115-project-tokens) may reuse a successful check for up to 60 seconds. After a transfer, create a token under the new owner. A private repository requires linked forge credentials from the account that created the token.
- Sent as `Authorization: Bearer fp_…` (env `FORGE_PAGES_TOKEN`). The token can't prove a ref or PR, so the CLI-supplied target and PR number are trusted within the token's scope.
- Repo admins can list and revoke tokens. Tokens are also revoked when their project is deleted, or when the account that created them is removed.

## 3.3 Authorization

1. The repository's namespace must be an **enabled namespace**. For GitLab, an enabled ancestor group also counts, matched by `namespace_path` prefix.
2. **Production** deploys require the signed branch ref to match `refs/heads/<production branch>`. Pull request and merge request tokens can only deploy previews. The production branch is stored server-side per project and defaults to `main` ([ADR-0007](../adr/0007-production-rules-enforced-server-side.md)). With project tokens, production requires `production:deploy`.
3. **Preview** deploys may only write `pr-<n>`, where `n` comes from the token when the forge provides it.
4. No repo-config field can widen these rules.

## 3.4 Projects

- The first authorized, validated upload (production or preview) registers the project after the [DNS conflict check](10-managed-tls.md#102-dns-authority). Commit the binding before waiting for TLS. A registered project can have zero deployments.
- Identity is `(forge host, immutable repo ID)`. The repo path and namespace are stored for display and refreshed on every deploy and every management call's permission lookup, so renames and transfers keep working (see [2.4](02-accounts-and-permissions.md#24-projects-and-permissions)).
- The project name is assigned on creation (see [Routing](04-routing-and-serving.md#42-project-names)). If the name is already bound to another project, the deploy **fails** with an error that explains how to set `name:` in the repo config.
- **Project-level settings** in the repo config (`name`, `domain`) are applied **only on production deploys**. Serving settings (`spa`, `redirects`, …) are stored per deployment, so previews test config changes too.

## 3.5 Activation, retention, rollback

- Stage and validate the upload. For production require the base wildcard. For a preview persist the project wildcard requirement, ensure both routing records and require the project wildcard. Reuse ready certificates immediately. Never hold a SQLite write transaction or the repository's deploy lock over a provider call or provisioning wait.
- Allow five minutes for required provisioning, with [progress in CI](06-cli-and-api.md#deploy-progress). Fail at once when the next attempt is scheduled after that deadline. On failure or timeout, discard the staged upload, preserve any previous active deployment and return an actionable error. Reconciliation may finish independently, but only another deploy can publish the failed upload's content.
- **Concurrency.** Serialize operations per repository. Only a newer deploy for the same environment can replace a queued deploy. Once validation succeeds, assign a new generation for that repository and environment. Rollback and preview deletion invalidate the affected generation. Project deletion invalidates every generation, even if the name is reused.
- **Activation after a wait.** Keep the original generation across every wait and requeue. Under the repository lock, check it again immediately before activation. A stale deploy returns `superseded` and discards its staging files. Rejoining the queue cannot revive it. Deployments to other environments remain independent.
- **Rename.** A production `name:` change keeps the old binding until the new name passes the DNS checks and all required certificates are ready. Commit the rename with activation or leave the previous production and previews serving. The same five-minute deadline applies. See [§10.2](10-managed-tls.md#102-dns-authority).
- Recheck authorization, project and target under the repository's lock before activation. Move files to `data/deployments/<id>` and commit the deployment and active pointer together. Keep in-flight reads working. Custom domain provisioning happens asynchronously and never blocks publication.
- Deleting or expiring a preview leaves its wildcard requirement intact. Project deletion, including namespace-wide deletion, triggers [durable cleanup](10-managed-tls.md#102-dns-authority).
- **Production retention**: keep the last **3** deployments (configurable). Older ones are deleted by the GC.
- **Rollback**: `git pages rollback <project> [<deployment-id>]` reactivates a retained production deployment. The next production deploy supersedes it as usual.
- **Preview retention**: only the latest deployment per preview.
- **Files**: accounts with write permission can browse and download the files of every retained deployment, active or not ([ADR-0020](../adr/0020-deployment-files.md)). They go when the deployment goes. Browsing never extends retention.

## 3.6 Preview cleanup

1. **Explicit**: GitLab runs `git pages deploy --delete` from the environment's `on_stop` job, and generic CI can do the same on PR close. The GitHub/Forgejo action doesn't delete previews, so it needs no extra token.
2. **TTL garbage collector**: previews not updated for **14 days** (configurable) are deleted. This catches failed jobs, missing workflows and fork edge cases.
3. Humans can delete previews: `git pages preview delete <project> <n>`.

## 3.7 Limits (defaults, configurable)

| Limit                          | Default                                                                                            |
| ------------------------------ | -------------------------------------------------------------------------------------------------- |
| Upload size (compressed)       | 500 MiB                                                                                            |
| Extracted size                 | 2 GiB                                                                                              |
| File count                     | 50 000                                                                                             |
| Single file                    | 100 MiB                                                                                            |
| Path length                    | 1 024 bytes                                                                                        |
| Concurrent deploys per project | 1 (others queue, at most 1 deploy per environment; the newest wins; waiting for TLS doesn't count) |
