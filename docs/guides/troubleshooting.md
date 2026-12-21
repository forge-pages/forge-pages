# Troubleshooting

> The [managed TLS design](../spec/10-managed-tls.md) is planned. The current release still uses production Caddy. Use the guide from your installed release for live operations.

## Start with `git pages doctor`

`git pages doctor` checks your local setup and the server:

| Check                                           | Fix                                                             |
| ----------------------------------------------- | --------------------------------------------------------------- |
| `forge-pages` on `PATH`                         | Reinstall, or add the install dir to `PATH`                     |
| `fp` is shadowed by a shell alias               | Run `unalias fp` after the alias loads, or use `forge-pages`    |
| `fp` or `git-pages` resolves to another program | Run `forge-pages doctor` to identify the conflicting executable |
| man page installed (`git pages --help`)         | Reinstall with `install.sh`, or use `git pages help`            |
| server reachable, version                       | Check `--server` / `FORGE_PAGES_SERVER`, DNS, TLS readiness     |
| logged in, session valid                        | `git pages login`                                               |
| only one admin on the server                    | `git pages invite create --admin` for a second admin            |

## Deploy errors

| Error code                                                                               | Meaning                                                                                                                                                                           | Fix                                                                                                                                                                                    |
| ---------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `namespace_not_enabled`                                                                  | The repo's owner isn't enabled on this server                                                                                                                                     | Owner logs in (personal) or an org owner runs `git pages namespace enable <host>/<org>`                                                                                                |
| `invalid_token`                                                                          | The token failed verification. The message says why: unknown issuer, wrong audience, too old (CI tokens are accepted for 10 minutes), expired, or a revoked/expired project token | Check `forges`/`oidc_issuer` in the server config; request `aud` = the server's audience (GitLab: `id_tokens: …: aud:`) or pass `--audience`; request the token right before deploying |
| `invalid_token` on Forgejo ("carries no repository ID")                                  | Forgejo 15 tokens have no IDs and the repository isn't publicly readable                                                                                                          | Use a project token for private repositories                                                                                                                                           |
| `not_production_branch`                                                                  | Production deploys must come from the production branch                                                                                                                           | Deploy from it, or `git pages project set <name> --production-branch <b>`                                                                                                              |
| `production_from_pr` / `preview_mismatch`                                                | A PR pipeline asked for production, or for another PR's preview                                                                                                                   | Let the CLI pick the target; don't pass `--production` in PR pipelines                                                                                                                 |
| `production_not_allowed` / `preview_not_allowed` / `scope_missing`                       | The project token lacks the scope for this target                                                                                                                                 | Create a token with `--scope production:deploy` or `--scope preview:deploy`, or pass `--preview <n>`                                                                                   |
| `preview_mismatch` (project token)                                                       | The token is bound to another pull/merge request (`--preview`)                                                                                                                    | Use a token for this PR, or one without `--preview`                                                                                                                                    |
| `name_taken`                                                                             | Another project holds the name                                                                                                                                                    | Set `name: <other>` in `forge-pages.yml` (applies on the next production deploy)                                                                                                       |
| `invalid_name` / `invalid_config`                                                        | `forge-pages.yml` is invalid (reserved name, bad redirect, forbidden header, …)                                                                                                   | Fix the file; the message names the field                                                                                                                                              |
| `superseded`                                                                             | A newer deploy, a rollback or a deletion for the same environment arrived while this one was waiting                                                                              | Nothing; the newer action wins                                                                                                                                                         |
| `dns_conflict`                                                                           | Existing DNS records at the project's name, or at its preview wildcard, conflict with the server                                                                                  | Remove the records, or set another `name:` in `forge-pages.yml`                                                                                                                        |
| `dns_unavailable`                                                                        | The server can't check the DNS records of a new name                                                                                                                              | Deploy again once the DNS provider is reachable                                                                                                                                        |
| `tls_unavailable` / `tls_timeout`                                                        | The certificate wasn't ready within five minutes, or the next attempt is later than that. Nothing was published                                                                   | See [certificates](#certificates), then deploy again                                                                                                                                   |
| `deploy_interrupted`                                                                     | The connection ended while the deploy was waiting for a certificate                                                                                                               | Deploy again                                                                                                                                                                           |
| `upload_too_large` / `too_large` / `file_too_large` / `too_many_files` / `path_too_long` | Upload, extracted size, single file, file count or path length over `limits`                                                                                                      | Shrink the site, or raise `limits` in the server config                                                                                                                                |
| `invalid_archive` / `invalid_entry` / `invalid_path`                                     | Links, `..`, absolute paths or device files in the upload                                                                                                                         | Don't ship symlinks in the build output                                                                                                                                                |

A custom domain already verified by another project is not an error: the deploy succeeds with a warning and the domain stays with the first project.

No CI identity token at all:

- **GitHub**: `permissions: id-token: write` missing, or a fork PR (no token by design).
- **Forgejo**: `enable-openid-connect: true` missing on the job, a runner older than v12.5 ("Unknown Property enable-openid-connect"), or Forgejo < 15 (use a project token).
- **GitLab**: `id_tokens:` missing, so `FORGE_PAGES_ID_TOKEN` is empty.

## Access and protection

See the [protection guide](protection.md).

| Error code or status                                 | Meaning                                                                                                | Fix                                                                                    |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------- |
| `obsolete_production_flag`                           | `--allow-production` or the `allow_production` field was removed                                       | `git pages token create <repo> --scope preview:deploy --scope production:deploy`       |
| `invalid_scope` / `invalid_token_scopes`             | Unknown scope, or `--preview` combined with a production scope                                         | Scopes: `preview:read`, `preview:deploy`, `production:read`, `production:deploy`       |
| `password_required` / `password_too_short`           | Password mode needs a password of at least 8 characters                                                | Answer the prompt, pass `--password-stdin` or `--generate-password`                    |
| `conflicting_password_sources` / `password_argument` | Both password sources, or a password on the command line                                               | Use one of `--password-stdin` and `--generate-password`; passwords are never arguments |
| `one_password_target`                                | `project set` with both environments in password mode                                                  | Run the command once per environment                                                   |
| `forbidden` on access changes                        | One PR needs repository write; production, the preview access and tokens need admin                    | Ask a repository admin                                                                 |
| 401 on a site                                        | No, or an invalid, expired or revoked token; browsers navigating to a page are sent to sign in instead | Send `Authorization: Bearer fp_…` with a read scope to the final hostname              |
| 403 on a site                                        | Signed in or token valid, but without access: no explicit repository read, wrong scope or PR           | Check the forge account's repository access, the token's scopes and `--preview`        |
| 429 on sign-in                                       | Too many wrong passwords from this IP                                                                  | Wait for the time shown (`Retry-After`)                                                |
| 503 on a site or sign-in                             | The forge couldn't be reached to verify access                                                         | Retry; check the forge's status                                                        |
| "Sign-in is not available"                           | The project's forge has no OAuth app configured on this server                                         | Configure the forge's `client_id`/`client_secret` ([forge setup](forges.md))           |

A visitor who signed in with the wrong forge account can choose **Use another account** on the denial page, or sign out at `/.forge-pages/logout` on the site.

## Preview comment missing

The comment is best effort and only produces a warning:

- GitHub: `permissions: pull-requests: write`.
- GitLab: `FORGE_PAGES_GITLAB_TOKEN` not set, or the token lacks `api` scope / Reporter role.
- `--no-comment` / `comment: false` set.

## Custom domain not working

`git pages domain status <project>` shows each domain's last check and only the records it found missing or wrong.

- Publish that TXT value at `_forge-pages.docs.tool.com`. Every domain has its own value.
- For a subdomain, set `CNAME docs.tool.com → docs.pages.example.com`. You can also use A/AAAA records pointing at the server, including for apex domains.

Then `git pages domain recheck <project> [domain]`. Domains failing for 7 days in a row are detached. Domains are only claimed by production deploys.

A ready alias serves the site directly when there is no active primary. Check both ownership and certificate readiness in [custom domains](custom-domains.md).

## Certificates

- Check `git pages project show <project>` and `git pages domain status <project>`. DNS verification alone does not mean HTTPS is ready. A 404 for an unknown name covered by a wildcard is expected.
- If registration fails, check existing records at the project and project wildcard names. Resolve conflicts or choose a free name. For preview failures check the configured zone, API access, project CNAMEs and challenge propagation.
- If provisioning times out after five minutes, or fails at once because the next attempt is too far away, fix the cause, retry the certificate as an instance admin and deploy again. The failed upload can never go live through a certificate retry.
- Instance admins can use the TLS tab or `git pages tls status`. If the API certificate is unavailable, inspect `./fp-infra tls status` and server logs locally. For custom names verify public port 80 routing. For untrusted certificates check `tls.staging`.
- After a `name:` change, previews return certificate errors until the new name's wildcard is ready. Check `git pages project show <project>`.
- A reported DNS conflict on a project from before managed TLS isn't repaired automatically. Remove the record at Porkbun, then retry.
- After resolving a failure, use `git pages tls retry '*.docs.pages.example.com'` or select a name interactively. A retry respects CA limits. Avoid deleting certificate storage to force issuance.

## Login

- GitHub device flow fails: enable _Device Flow_ in the OAuth app; otherwise login falls back to the browser.
- `invite required`: unknown forge identities need `git pages login --invite <code>`.
- Callback errors: the OAuth app's callback must be exactly `<public_url>/auth/<forge host>/callback`.
