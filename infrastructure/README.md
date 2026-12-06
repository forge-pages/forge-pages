# git-pages: docker compose deployment

Production setup for a [git-pages](https://github.com/git-pages/git-pages) server: the server container plus Caddy, which terminates TLS with on-demand certificates. Mirrored from `infrastructure/` in the main repository.

| File                 | Purpose                                                                  |
| -------------------- | ------------------------------------------------------------------------ |
| `_base.yml`          | git-pages server + Caddy on an internal network; only Caddy is published |
| `prod.yml`           | Ports 80/443 and the production `Caddyfile`                              |
| `local.yml`          | Same stack on `https://pages.localhost` with Caddy's local CA            |
| `versions.env`       | Pinned image versions (updated by Renovate)                              |
| `.env.example`       | Domains, ACME e-mail, encryption key, OAuth credentials                  |
| `server.example.yml` | Server config (forges, limits); secrets come from `.env`                 |
| `gp-infra`           | Helper script for setup, start/stop, update and backups                  |

## Install

Requirements: a Linux host with Docker (Compose v2), ports 80 and 443 reachable, `openssl` and `gpg`.

```sh
git clone https://github.com/git-pages/docker-compose.git git-pages && cd git-pages
git checkout "$(git tag --sort=-v:refname | grep -v beta | head -1)"
./gp-infra setup     # .env + server.yml, encryption key, base domain, ACME e-mail
./gp-infra start
```

### DNS

Point both the base domain and its wildcard at the host:

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

The wildcard also matches preview hosts like `pr-42.docs-acme.pages.example.com`. Use a **dedicated registered domain** for pages (not your company domain): sites are untrusted content and share that registrable domain.

### OAuth apps

Create one OAuth app per forge in `server.yml`, with the callback URL `<PUBLIC_URL>/auth/<forge host>/callback` (e.g. `https://pages.example.com/auth/github.com/callback`), and put the client ID and secret into `.env`. Per-forge details (scopes, GitHub device flow): see the [forge setup guide](https://github.com/git-pages/git-pages/blob/main/docs/guides/forges.md).

### Claim the server

The first login becomes admin. Do it right after the first start, before announcing the server:

```sh
git pages login --server https://pages.example.com
```

`./gp-infra start` reminds you while the server is unclaimed. Then invite others with `git pages invite create`.

## Operations

| Command                                        | Does                                                                                         |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `./gp-infra start` / `stop` / `restart` / `ps` | Manage the stack                                                                             |
| `./gp-infra logs [git-pages\|caddy]`           | Follow logs                                                                                  |
| `./gp-infra update [tag]`                      | Backup, check out the release tag (default: latest), pull, restart                           |
| `./gp-infra backup`                            | Consistent snapshot (SQLite `VACUUM INTO` + deployments), encrypted with gpg into `backups/` |
| `./gp-infra backup-verify <file>`              | Decrypt and sanity-check a backup                                                            |
| `./gp-infra backup-restore <file>`             | Stop the server, replace its data, start it                                                  |
| `./gp-infra config` / `version`                | Effective compose config / versions                                                          |

Global options: `--local` (use `local.yml`), `--dry-run` (print commands only).

Backups include a copy of `.env`, which holds the encryption key for stored forge tokens. Store them accordingly. Set `BACKUP_PASSPHRASE` in `.env` for unattended backups (e.g. from cron), otherwise gpg prompts.

## Try it locally

```sh
./gp-infra --local setup
./gp-infra --local start   # https://pages.localhost
```

## Security notes

- The internal listener (`:8081`, `/tls/ask`) is only on the compose network. Never publish it: it decides which hosts get certificates.
- The server never sets cookies on site hosts, and the API uses bearer tokens only.
