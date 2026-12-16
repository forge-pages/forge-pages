# forge-pages: docker compose deployment

Production setup for a [forge-pages](https://github.com/forge-pages/forge-pages) server: the server container plus Caddy, which terminates TLS with one DNS-01 wildcard certificate for the base domain (via Porkbun) and on-demand certificates for custom domains. Mirrored from `infrastructure/` in the main repository.

| File                 | Purpose                                                                                                  |
| -------------------- | -------------------------------------------------------------------------------------------------------- |
| `_base.yml`          | forge-pages server + Caddy on an internal network; only Caddy is published                               |
| `prod.yml`           | Ports 80/443 and the production `Caddyfile`                                                              |
| `local.yml`          | Same stack on `https://pages.localhost` with Caddy's local CA                                            |
| `versions.env`       | Image pins (Forge Pages releases; Caddy and its Porkbun module via Renovate)                             |
| `.env.example`       | Secrets (encryption key, OAuth credentials, backup passphrase, Porkbun API keys) and Caddy's ACME e-mail |
| `server.example.yml` | All server settings (URL, domain, forges, limits); references the secrets in `.env`                      |
| `fp-infra`           | Helper script for setup, start/stop, update and backups                                                  |
| `caddy/Dockerfile`   | Caddy with the Porkbun DNS module, published as `ghcr.io/forge-pages/caddy`                              |

## Install

Requirements: a Linux host with Docker (Compose v2), ports 80 and 443 reachable, `openssl` and `gpg`, and the pages domain's DNS at Porkbun.

```sh
git clone https://github.com/forge-pages/docker-compose.git forge-pages && cd forge-pages
./fp-infra checkout  # newest stable release (else the newest pre-release), or ./fp-infra checkout <tag>
./fp-infra setup     # server.yml + .env: base domain, encryption key, ACME e-mail, Porkbun API keys
./fp-infra start
```

### DNS

Point both the base domain and its wildcard at the host:

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

The wildcard also matches preview hosts like `pr-42--docs.pages.example.com`. Use a **dedicated registered domain** for pages (not your company domain): sites are untrusted content and share that registrable domain.

### TLS

Caddy gets one certificate for `pages.example.com` and `*.pages.example.com` via the DNS-01 challenge, so it needs API access to the domain at Porkbun:

1. Create an API key at [porkbun.com/account/api](https://porkbun.com/account/api).
2. Enable **API Access** for the pages domain in Porkbun's domain management.
3. Enter the key and secret key when `./fp-infra setup` asks (stored in `.env` as `PORKBUN_API_KEY` / `PORKBUN_API_SECRET_KEY`).

Custom domains get their own certificates over HTTP-01 on first request, once verified.

The production stack takes the base domain from `FORGE_PAGES_BASE_DOMAIN` in the shell, then `.env`, then `base_domain` in `server.yml`. Both Caddy and the server use that value.

### OAuth apps

Create one OAuth app per forge in `server.yml`, with the callback URL `<public_url>/auth/<forge host>/callback` (e.g. `https://pages.example.com/auth/github.com/callback`), and put the client ID and secret into `.env`. Per-forge details (scopes, GitHub device flow): see the [forge setup guide](https://github.com/forge-pages/forge-pages/blob/main/docs/guides/forges.md).

### Claim the server

The first login becomes admin. Do it right after the first start, before announcing the server:

```sh
git pages login --server https://pages.example.com
```

`./fp-infra start` reminds you while the server is unclaimed. Then invite others with `git pages invite create`.

## Operations

| Command                                        | Does                                                                                         |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `./fp-infra start` / `stop` / `restart` / `ps` | Manage the stack (`start` waits until the server is healthy)                                 |
| `./fp-infra logs [forge-pages\|caddy]`         | Follow logs                                                                                  |
| `./fp-infra checkout [tag]`                    | Check out a release tag (default: newest stable)                                             |
| `./fp-infra update [tag]`                      | Backup, check out the release tag (default: newest stable), pull, restart                    |
| `./fp-infra backup`                            | Consistent snapshot (SQLite `VACUUM INTO` + deployments), encrypted with gpg into `backups/` |
| `./fp-infra backup-verify <file>`              | Decrypt a backup and have the server check it (`forge-pages-server restore --check`)         |
| `./fp-infra backup-restore <file>`             | Check, stop the server, replace its data (`forge-pages-server restore`), start it            |
| `./fp-infra config` / `version`                | Effective compose config / versions                                                          |

Global option: `--local` (use `local.yml`).

Backups include a copy of `.env`, which holds the encryption key for stored forge tokens. Store them accordingly. Set `BACKUP_PASSPHRASE` in `.env` for unattended backups (e.g. from cron), otherwise gpg prompts.

### First upgrade to wildcard TLS

Enable API access for the pages domain at Porkbun and create an API key. The old `update` command keeps running the old helper after checkout. Run these commands separately so the new helper reads the base domain and prompts for both Porkbun keys.

```sh
./fp-infra backup
./fp-infra checkout  # latest stable release, or specify the target tag
./fp-infra setup
./fp-infra pull
./fp-infra start
```

## Try it locally

```sh
./fp-infra --local setup
./fp-infra --local start   # https://pages.localhost
```

## Security notes

- The internal listener (`:8081`, `/tls/ask`) is only on the compose network. Never publish it: it decides which custom domains get certificates.
- The Porkbun API keys are passed to the Caddy container only. Enable API access only for the pages domain.
- The server never sets cookies on site hosts, and the API uses bearer tokens only.
