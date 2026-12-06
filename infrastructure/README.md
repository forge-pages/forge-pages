# forge-pages: docker compose deployment

Production setup for a [forge-pages](https://github.com/forge-pages/forge-pages) server: the server container plus Caddy, which terminates TLS with on-demand certificates. Mirrored from `infrastructure/` in the main repository.

| File                 | Purpose                                                                    |
| -------------------- | -------------------------------------------------------------------------- |
| `_base.yml`          | forge-pages server + Caddy on an internal network; only Caddy is published |
| `prod.yml`           | Ports 80/443 and the production `Caddyfile`                                |
| `local.yml`          | Same stack on `https://pages.localhost` with Caddy's local CA              |
| `versions.env`       | Pinned image versions (updated by Renovate)                                |
| `.env.example`       | Domains, ACME e-mail, encryption key, OAuth credentials                    |
| `server.example.yml` | Server config (forges, limits); secrets come from `.env`                   |
| `fp-infra`           | Helper script for setup, start/stop, update and backups                    |

## Install

Requirements: a Linux host with Docker (Compose v2), ports 80 and 443 reachable, `openssl` and `gpg`.

The container image is private. On the deployment host, authenticate to `ghcr.io` with a GitHub personal access token (classic) with `read:packages` and access to the package. [GitHub Container Registry authentication](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry#authenticating-to-the-container-registry)

```sh
git clone https://github.com/forge-pages/docker-compose.git forge-pages && cd forge-pages
git checkout "$(git tag --sort=-v:refname | grep -v beta | head -1)"
./fp-infra setup     # .env + server.yml, encryption key, base domain, ACME e-mail
./fp-infra start
```

### DNS

Point both the base domain and its wildcard at the host:

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

The wildcard also matches preview hosts like `pr-42.docs-acme.pages.example.com`. Use a **dedicated registered domain** for pages (not your company domain): sites are untrusted content and share that registrable domain.

### OAuth apps

Create one OAuth app per forge in `server.yml`, with the callback URL `<PUBLIC_URL>/auth/<forge host>/callback` (e.g. `https://pages.example.com/auth/github.com/callback`), and put the client ID and secret into `.env`. Per-forge details (scopes, GitHub device flow): see the [forge setup guide](https://github.com/forge-pages/forge-pages/blob/main/docs/guides/forges.md).

### Claim the server

The first login becomes admin. Do it right after the first start, before announcing the server:

```sh
git pages login --server https://pages.example.com
```

`./fp-infra start` reminds you while the server is unclaimed. Then invite others with `git pages invite create`.

## Operations

For an existing git-pages installation, stop the old stack and keep its `.env` and `server.yml`. To reuse the existing database and deployments, set `FORGE_PAGES_DATA_VOLUME=git-pages_git-pages-data` and `FORGE_PAGES_DATA_VOLUME_EXTERNAL=true` before starting the new stack. Use the actual volume name if the old stack used a custom Compose project name. You can also restore a git-pages backup into a fresh volume.

| Command                                        | Does                                                                                         |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `./fp-infra start` / `stop` / `restart` / `ps` | Manage the stack                                                                             |
| `./fp-infra logs [forge-pages\|caddy]`         | Follow logs                                                                                  |
| `./fp-infra update [tag]`                      | Backup, check out the release tag (default: latest), pull, restart                           |
| `./fp-infra backup`                            | Consistent snapshot (SQLite `VACUUM INTO` + deployments), encrypted with gpg into `backups/` |
| `./fp-infra backup-verify <file>`              | Decrypt and sanity-check a backup                                                            |
| `./fp-infra backup-restore <file>`             | Stop the server, replace its data, start it                                                  |
| `./fp-infra config` / `version`                | Effective compose config / versions                                                          |

Global options: `--local` (use `local.yml`), `--dry-run` (print commands only).

Backups include a copy of `.env`, which holds the encryption key for stored forge tokens. Store them accordingly. Set `BACKUP_PASSPHRASE` in `.env` for unattended backups (e.g. from cron), otherwise gpg prompts.

## Try it locally

```sh
./fp-infra --local setup
./fp-infra --local start   # https://pages.localhost
```

## Security notes

- The internal listener (`:8081`, `/tls/ask`) is only on the compose network. Never publish it: it decides which hosts get certificates.
- The server never sets cookies on site hosts, and the API uses bearer tokens only.
