# Operator guide

> The [managed TLS design](../spec/10-managed-tls.md) is planned. The current release still uses production Caddy. Use the guide from your installed release for live operations.

Run one active server using the [Compose stack](../../infrastructure/README.md). Forge Pages handles HTTPS directly.

## Dashboard upgrade

Release 0.5.0 uses CLI management. For the [dashboard release](../spec/12-web-management.md), back up the data directory and config, then upgrade the server, CLI (including TUI), scripts and other list consumers together. Follow the [pagination migration](../spec/13-api-contract.md). Verify login, list a second page and check a protected site before opening access. Restore the matching backup and binaries together if rollback is necessary.

Claim an empty instance privately using the public URL or CLI. The first successful management login becomes admin. Configure a second admin for recovery. Keep the existing OAuth callback for each forge. Verify browser redirects and preserve Origin, cookies and Authorization through any proxy.

The server enables the dashboard by default. Set `FORGE_PAGES_WEB_ENABLED=false` or use the following server configuration to keep CLI management and the text landing page.

```yaml
web:
  enabled: false
```

This also disables management cookie authentication and web invites. Viewer login and CLI OAuth continue working. Use `sessions.ttl` for both management clients. Revoke existing sessions separately if needed.

## 1. Prerequisites

- A Linux host with Docker and Compose v2, reachable on TCP 80 and 443 and, for HTTP/3, the UDP port in `public_url` (default 443).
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

For HTTP/3, `fp-infra` publishes the UDP port from `public_url` (default 443) and maps it to container UDP 8443. All hosts advertise this UDP port, including custom domains served on TCP 443. For TCP only, set `tls.http3: false` in `server.yml` and run `./fp-infra start` to apply the change and remove the UDP mapping. Check for overrides in `.env` first.

### Without docker compose

Run `forge-pages-server --config /etc/forge-pages/server.yml` as a non-root user. Forward TCP 80 and 443 to its HTTP and HTTPS listeners. For HTTP/3, forward the UDP port in `public_url` (default 443) to the UDP port at `https_listen` (default 8443) for every domain. If UDP is unavailable, set `tls.http3: false` to stop advertising HTTP/3. Keep the diagnostics listener private and persist the entire data directory.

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

## Protection upgrade

The protection release lets projects make production and previews [private or password protected](protection.md). The upgrade needs no configuration change and no new OAuth callback: viewer sign-in reuses each forge's OAuth app and its `/auth/<forge>/callback` URL. Migrations keep URLs, public access and every deploy token's secret and deploy rights (as `preview:deploy`, plus `production:deploy` where production was allowed). Tokens get no read access.

1. Make and verify a backup (`./fp-infra backup`, then `backup-verify`). Keep the previous release tag.
2. Update scripts that create tokens: `--allow-production` is removed (use `--scope preview:deploy --scope production:deploy`). Upgrade CLIs and CI images together with the server.
3. Run `./fp-infra update <tag>`. Then open an existing site and a preview and check they are still public, and that `git pages token list <project>` shows the expected scopes.
4. Register a test project with `git pages project create <host>/<owner>/<repo> --preview-access private` and deploy a preview to check sign-in before relying on it.

The binary embeds the sign-in page under `/auth/viewer/` on the public URL: no Node.js or external assets are needed at runtime.

### Server defaults

All settings are optional ([reference](../spec/05-configuration.md#planned-viewer-settings)):

```yaml
access:
  production: { default: public } # public or private
  previews: { default: public } # public or private
  sessions: { password: 7d, oauth: 7d } # how long a viewer stays signed in
  password_attempts: { per_ip_and_policy_per_minute: 5, per_ip_per_minute: 30 }
  trusted_proxies: [] # reverse proxies in front of the server, e.g. [127.0.0.1]
```

Behind a reverse proxy such as Caddy, list its address in `trusted_proxies`. Otherwise everyone shares the proxy's address for the sign-in limits: five wrong passwords lock a policy for all visitors, and only 30 dashboard and 30 CLI logins can start per minute. Only list proxies you run: the server then trusts their `X-Forwarded-For` header.

A default applies to every environment without its own setting, immediately and without redeploying. Check `git pages project access <project>` for inherited environments before switching a default to `private`. Repository admins can still make their production or previews public or password protected.

### Rolling back

The previous release ignores protection and serves every site publicly. Never roll back while traffic reaches protected content.

1. Block public traffic to the server (stop it, or close ports 80/443 at the firewall).
2. Restore a verified pre-upgrade backup of database, configuration and deployments with the previous release (`./fp-infra backup-restore`, then `./fp-infra update <previous tag>`).
3. Before reopening traffic, delete protected content (`git pages preview delete`, `git pages project delete`) or protect it externally, for example with a proxy in front of the affected hostnames.
4. Project tokens revoked since the backup are valid again in the restored database: revoke them again. Tokens created since the backup are lost; recreate them.
