# Operator guide

How to run a forge-pages server: install, DNS, claiming, backups and upgrades. The reference setup is the docker compose stack in [`infrastructure/`](../../infrastructure/README.md): the forge-pages server plus Caddy for TLS.

## 1. Prerequisites

- A Linux host with Docker and Compose v2, reachable on ports 80 and 443.
- A domain for pages, with its DNS at [Porkbun](https://porkbun.com) for the reference stack (other providers: see [TLS with another DNS provider](#tls-with-another-dns-provider)). Use a **dedicated registered domain** (e.g. `example-pages.com`, or `pages.example.com` only if `example.com` hosts nothing sensitive). Every site is untrusted content and shares this registrable domain, so cookies set on it could reach other sites. For public multi-tenant servers, consider adding it to the Public Suffix List.
- An OAuth app on every forge you want to support ([forge setup](forges.md)).

## 2. DNS

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

The wildcard covers projects (`docs.pages.example.com`) and previews (`pr-42--docs.pages.example.com`).

Caddy gets one wildcard certificate for `pages.example.com` and `*.pages.example.com` via the DNS-01 challenge. For that it needs Porkbun API access:

1. Create an API key at [porkbun.com/account/api](https://porkbun.com/account/api).
2. Enable **API Access** for the pages domain in Porkbun's domain management. Leave it off for other domains.
3. `./fp-infra setup` asks for the key and the secret key and stores them in `.env` (`PORKBUN_API_KEY`, `PORKBUN_API_SECRET_KEY`).

Custom domains aren't in your zone; they get their own certificates over HTTP-01 on first request.

## 3. Install

```sh
git clone https://github.com/forge-pages/docker-compose.git forge-pages && cd forge-pages
tag=$(git tag --sort=-v:refname | grep -v -- -beta | head -1)   # newest stable release
git checkout "${tag:-$(git -c versionsort.suffix=- tag --sort=-v:refname | head -1)}"   # else newest pre-release
./fp-infra setup
./fp-infra start
```

`setup` creates `server.yml` and `.env` (mode 0600), writes the base domain into `server.yml`, generates `FORGE_PAGES_ENCRYPTION_KEY`, asks for the ACME e-mail and the Porkbun API keys, and checks ports 80/443. `server.yml` holds every server setting; `.env` holds only secrets (referenced from `server.yml` as `${VAR}`) and the values Caddy and `fp-infra` read. Remove forges you don't use from `server.yml`. All settings are documented in [spec 5.1](../spec/05-configuration.md#51-server-config); every key can be overridden with `FORGE_PAGES_<KEY>` env vars.

### Without docker compose

The server is a single static binary, separate from the CLI: `forge-pages-server --config /etc/forge-pages/server.yml` (release archives `forge-pages-server_<version>_<os>_<arch>.tar.gz`). Put any reverse proxy in front. It needs a wildcard certificate for `<base domain>` and `*.<base domain>`, and for custom domains on-demand TLS gated by `GET http://127.0.0.1:8081/tls/ask?domain=<host>` (see `infrastructure/Caddyfile`). Never expose the internal listener.

### TLS with another DNS provider

The `ghcr.io/forge-pages/caddy` image only contains the Porkbun module. For another provider, build Caddy with [its module](https://caddyserver.com/docs/modules/) (see `infrastructure/caddy/Dockerfile`), set `CADDY_IMAGE` in `.env` to that image, and change the `dns` block in the `Caddyfile`.

## 4. Claim the server

The **first login becomes admin**. Claim the server right after the first start:

```sh
git pages login --server https://pages.example.com
```

Until then the server logs `server is unclaimed: the next login becomes admin` on startup and every 10 minutes. Then:

```sh
git pages invite create            # hand the code over out-of-band
git pages invite create --admin    # a second admin is strongly recommended
```

There are no server-local admin commands. If every admin loses access to their forge account, recovery means editing the SQLite database by hand, so keep at least two admins (`git pages doctor` warns otherwise).

## 5. Backups

```sh
./fp-infra backup                       # → backups/forge-pages-<ts>.tar.gz.gpg
./fp-infra backup-verify backups/…gpg
./fp-infra backup-restore backups/…gpg
```

A backup captures SQLite and its published deployment files together, in a one-off container of the server image on the same data volume. The server can continue serving sites while the snapshot runs. The snapshot holds a SQLite write lock until it finishes copying files, so database writes can time out during large backups. `fp-infra` adds `.env` and `server.yml` to the archive and encrypts it with `gpg --symmetric`. Set `BACKUP_PASSPHRASE` in `.env` for cron:

```cron
17 3 * * * cd /opt/forge-pages && ./fp-infra backup >> backups/backup.log 2>&1
```

The encryption key in `.env` protects stored forge OAuth tokens. Without it, restored servers still work, but users have to log in again.

`backup-verify` and `backup-restore` hand the decrypted snapshot to `forge-pages-server restore [--check]`, so the server itself validates the backup and lays out its data directory.

## 6. Upgrades

```sh
./fp-infra update            # latest stable release
./fp-infra update v1.2.3     # a specific release
```

`update` takes a backup, checks out the release tag of the compose repo (which pins the image in `versions.env`), pulls and restarts. Database migrations run automatically on startup. Read the changelog for breaking changes before major upgrades.

## 7. Monitoring

- `GET /healthz` on the public listener (the container healthcheck uses `forge-pages-server healthcheck`).
- Logs are JSON in the example config (`log.format: json`); `./fp-infra logs forge-pages`.
- Caddy renews the wildcard certificate on its own. If renewal fails (e.g. revoked Porkbun API keys), `./fp-infra logs caddy` shows the DNS-01 errors weeks before it expires.
