# forge-pages: docker compose deployment

This guide describes the planned single-server production stack. The current release still uses Caddy. Follow the README matching your release until the migration ships. See the [operator guide](https://github.com/forge-pages/forge-pages/blob/main/docs/guides/operator.md) before upgrading.

| File                 | Purpose                                                                                    |
| -------------------- | ------------------------------------------------------------------------------------------ |
| `_base.yml`          | Server, health check, private network and persistent data                                  |
| `prod.yml`           | Publish TCP 80/443 directly on Forge Pages                                                 |
| `http3.yml`          | Publish the UDP port from `public_url` when HTTP/3 is enabled                              |
| `local.yml`          | Try the stack on `https://pages.localhost` with Caddy's local CA (`Caddyfile.local`)       |
| `versions.env`       | Image pins (Forge Pages releases and Caddy via Renovate)                                   |
| `.env.example`       | Secrets (encryption key, OAuth credentials, backup passphrase) and Porkbun API credentials |
| `server.example.yml` | All server settings (URL, domain, forges, limits); references the secrets in `.env`        |
| `fp-infra`           | Helper script for setup, start/stop, update and backups                                    |

## Install

Requirements: a Linux host with Docker (Compose v2), TCP ports 80 and 443 reachable, the UDP port from `public_url` (default 443) for HTTP/3, `openssl` and `gpg`.

For HTTP/3, `fp-infra` maps the public UDP port to container UDP 8443 for all sites, including custom domains. For TCP only, set `tls.http3: false` in `server.yml` and run `./fp-infra start` to apply the change. This omits `http3.yml` and releases the host UDP port. The `FORGE_PAGES_TLS_HTTP3` and `FORGE_PAGES_PUBLIC_URL` settings in `.env` take precedence over `server.yml`.

```sh
git clone https://github.com/forge-pages/docker-compose.git forge-pages && cd forge-pages
./fp-infra checkout  # newest stable release (else the newest pre-release), or ./fp-infra checkout <tag>
./fp-infra setup     # server.yml + .env: base domain, encryption key, contact email, Porkbun zone and API credentials
./fp-infra start
```

`setup` ends with a check of both files by the server image. `start` works once that check has passed. Run `setup` again to change the domain, zone or credentials.

### DNS

Point both the base domain and its wildcard at the host:

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

Reserve the subtree for Forge Pages. It creates and repairs project CNAMEs for previews and manages ACME TXT records. Enable Porkbun API access for the explicit zone and keep all other services outside the subtree. Sites share a registrable domain, so use a dedicated domain where possible.

### OAuth apps

Create one OAuth app per forge in `server.yml`, with the callback URL `<public_url>/auth/<forge host>/callback` (e.g. `https://pages.example.com/auth/github.com/callback`), and put the client ID and secret into `.env`. Per-forge details (scopes, GitHub device flow): see the [forge setup guide](https://github.com/forge-pages/forge-pages/blob/main/docs/guides/forges.md).

### Claim the server

The first login becomes admin. Do it right after the first start, before announcing the server:

```sh
git pages login --server https://pages.example.com
```

`./fp-infra start` reminds you while the server is unclaimed. Then invite others with `git pages invite create`.

## Operations

| Command                                        | Does                                                                                                                                               |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `./fp-infra start` / `stop` / `restart` / `ps` | Manage the stack (`start` waits until the server is healthy)                                                                                       |
| `./fp-infra logs [forge-pages\|caddy]`         | Follow server logs (Caddy is local only)                                                                                                           |
| `./fp-infra tls status`                        | Inspect certificate health locally, including when the public API lacks TLS                                                                        |
| `./fp-infra checkout [tag]`                    | Check out a release tag (default: newest stable)                                                                                                   |
| `./fp-infra update [tag]`                      | Backup, check out the release tag (default: newest stable), pull, restart. Not for the first upgrade from a Caddy release (see the operator guide) |
| `./fp-infra backup`                            | Consistent snapshot (SQLite, deployments and durable TLS state), encrypted with gpg into `backups/`                                                |
| `./fp-infra backup-verify <file>`              | Decrypt a backup and have the server check it (`forge-pages-server restore --check`)                                                               |
| `./fp-infra backup-restore <file>`             | Check, stop the server, replace its data (`forge-pages-server restore`), start it                                                                  |
| `./fp-infra config` / `version`                | Effective compose config / versions                                                                                                                |

Global option: `--local` (use `local.yml`).

Backups contain certificate private keys and a copy of `.env`, which holds the encryption key for stored forge tokens. Store them accordingly. Set `BACKUP_PASSPHRASE` in `.env` for unattended backups (e.g. from cron), otherwise gpg prompts.

## Try it locally

```sh
./fp-infra --local setup
./fp-infra --local start   # https://pages.localhost
```

This needs no Porkbun account. The server speaks plain HTTP to a local Caddy, listening on `127.0.0.1` only. Local setup writes `server.local.yml` (your `server.yml` or the example without its `tls` section) and leaves `server.yml` alone.

## Security notes

- Keep the diagnostics listener private. Use `./fp-infra tls status` locally to inspect coverage without public HTTPS.
- Protected sites use host-only viewer cookies. Keep authorization headers intact. The planned [dashboard](../docs/spec/12-web-management.md) also uses a separate host-only management cookie on the public URL. Preserve the original origin and never log credentials.
