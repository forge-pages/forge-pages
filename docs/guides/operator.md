# Operator guide

> The [managed TLS design](../spec/10-managed-tls.md) is planned. The current release still uses production Caddy. Use the guide from your installed release for live operations.

Run one active server using the [Compose stack](../../infrastructure/README.md). Forge Pages handles HTTPS directly.

## 1. Prerequisites

- A Linux host with Docker and Compose v2, reachable on ports 80 and 443.
- A domain for pages. Use a **dedicated registered domain** (e.g. `example-pages.com`, or `pages.example.com` only if `example.com` hosts nothing sensitive). Every site is untrusted content and shares this registrable domain, so cookies set on it could reach other sites. For public multi-tenant servers, consider adding it to the Public Suffix List.
- An OAuth app on every forge you want to support ([forge setup](forges.md)).

## 2. DNS

```
pages.example.com.    A/AAAA  <server IP>
*.pages.example.com.  A/AAAA  <server IP>
```

Configure the authoritative Porkbun zone (`example.com` here) and enable API access for that zone. Restrict the key to DNS operations and that zone where possible. Reserve project names, their wildcards and ACME challenge TXT names for Forge Pages. It repairs address conflicts automatically once a project has passed the DNS conflict check. Never place unrelated services in that subtree. The server leaves parent-domain mail records alone.

The first preview adds two CNAMEs pointing to the base, e.g. `docs.pages.example.com` and `*.docs.pages.example.com`. Keep them through renewal. See [DNS authority](../spec/10-managed-tls.md#102-dns-authority).

## 3. Install

```sh
git clone https://github.com/forge-pages/docker-compose.git forge-pages && cd forge-pages
tag=$(git tag --sort=-v:refname | grep -v -- -beta | head -1)   # newest stable release
git checkout "${tag:-$(git -c versionsort.suffix=- tag --sort=-v:refname | head -1)}"   # else newest pre-release
./fp-infra setup
./fp-infra start
```

`setup` creates `server.yml` and `.env` (mode 0600), writes the base domain into `server.yml`, generates `FORGE_PAGES_ENCRYPTION_KEY`, asks for the ACME email, Porkbun zone and credentials, and checks ports 80/443. `server.yml` holds every server setting; `.env` holds only secrets (referenced from `server.yml` as `${VAR}`) and values used by `fp-infra`. Remove forges you don't use from `server.yml`. All settings are documented in [spec 5.1](../spec/05-configuration.md#51-server-config); every key can be overridden with `FORGE_PAGES_<KEY>` env vars.

### Without docker compose

Run `forge-pages-server --config /etc/forge-pages/server.yml` as a non-root user. Forward TCP 80 and 443 to its HTTP and HTTPS listeners. Keep the diagnostics listener private and persist the entire data directory.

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

A backup captures SQLite, published deployments and persistent TLS state together, in a one-off container of the server image on the same data volume. The server can continue serving sites while the snapshot runs. The snapshot holds a SQLite write lock until it finishes copying files, so database writes can time out during large backups. `fp-infra` adds `.env` and `server.yml` to the archive and encrypts it with `gpg --symmetric`. Set `BACKUP_PASSPHRASE` in `.env` for cron:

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

### First upgrade to managed TLS

Use the manual procedure below for the first upgrade. The new Compose files require a setup marker independent of Porkbun credentials. If you run `./fp-infra update` from the old release, Compose stops at the missing marker and the existing stack keeps running. Return to the old files with `./fp-infra checkout <old tag>` before proceeding.

1. Schedule a maintenance window. Make and verify an encrypted backup, retain the previous release, configuration and Caddy volumes, and inspect DNS for conflicts under registered projects.
2. Run `./fp-infra stop` while still on the old release, so that Caddy stops too. The volumes stay.
3. Run `./fp-infra checkout <new tag>`, then `./fp-infra setup`. Confirm the Porkbun zone, credentials and contact email. Setup writes `FP_MANAGED_TLS_READY` to `.env` after confirming the old stack is stopped and validating the configuration. Never set the marker manually. Run `./fp-infra start`.
4. Allow fresh issuance. No Caddy certificates are imported. Active previews and verified custom domains provision automatically. Check `./fp-infra tls status`. It also lists DNS conflicts of existing projects, which the server reports but doesn't repair. Remove those records yourself. Then test the API, production, an existing preview and custom-domain redirects before reopening traffic.
5. To roll back, stop the new server and restore the old release, pre-upgrade `.env` without the marker, `server.yml`, database and deployments. Reconnect the retained Caddy volumes. Check DNS changes against the original records. A database restore cannot undo external DNS writes.

Legacy backups without TLS files trigger fresh provisioning. Protect encrypted archives and temporary decrypted snapshots as private keys. Review restored credentials separately before starting.

## 7. Monitoring

- `GET https://<base domain>/healthz` from outside. The container healthcheck runs `forge-pages-server healthcheck` against the private listener.
- Logs are JSON in the example config (`log.format: json`); `./fp-infra logs forge-pages`.
- Check `git pages tls status --json` as instance admin or `./fp-infra tls status` locally for expiry and renewal trouble. A TLS failure degrades coverage without failing liveness. After fixing the cause, run `git pages tls retry` and select a name.

## Managed TLS release checks

Before the first rollout, confirm the local ACME job passes on hosted CI. Separately, use a disposable Porkbun subtree and Let's Encrypt staging to check propagation, individual HTTP-01, nested previews, renewal and cleanup. Confirm production cannot select staging credentials or certificates. Keep live provider tests outside CI.

Coordinate publication of `infrastructure/` with the release because pushes to main mirror it to the public Compose repository. Follow the [first upgrade procedure](#first-upgrade-to-managed-tls), verify live URLs and logs, and remove planned-feature notices only once shipped.

## Planned protection upgrade

Use the [protection guide](protection.md) when the feature ships. Back up the database and configuration. Automatic migrations preserve existing URLs, public access under unchanged defaults and deployment credentials. No additional OAuth callback is required. Update scripts that create tokens before upgrading the CLI. Check inherited policies before setting either server default to private, as existing sites follow that change immediately.
