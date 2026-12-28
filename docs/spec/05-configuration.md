# 5. Configuration

## 5.1 Server config

Location: `/etc/forge-pages/server.yml`, `--config`, or `$FORGE_PAGES_CONFIG`. Without a file, the server is configured from env vars alone.

- `${VAR}` and `${VAR:-default}` in the file are replaced from the environment before parsing. An unset variable without a default is an error.
- Every scalar key can be overridden by an env var `FORGE_PAGES_<PATH>`, with the YAML path upper-cased and joined by `_` (e.g. `FORGE_PAGES_PUBLIC_URL`, `FORGE_PAGES_PREVIEWS_TTL`, `FORGE_PAGES_LIMITS_MAX_UPLOAD_SIZE`). `FORGE_PAGES_<PATH>_FILE` reads the value from a file. Lists of strings take comma-separated values. The `forges` list can only be set in the file.
- Secrets can be given as `*_file` keys (`encryption_key_file`, `client_secret_file`, `tls.porkbun.api_key_file`, `tls.porkbun.secret_api_key_file`).
- Durations accept Go syntax plus days (`90s`, `12h`, `7d`, `1d12h`); sizes accept `KiB`/`MiB`/`GiB` (and `KB`/`MB`/`GB`).
- Unknown keys are an error.

```yaml
public_url: https://pages.example.com # API + login + default OIDC audience
base_domain: pages.example.com # sites live under *.base_domain
listen: ':8080' # HTTP-01 and HTTP redirects
https_listen: ':8443' # HTTPS
internal_listen: '127.0.0.1:8081' # private diagnostics
data_dir: /data # SQLite, deployments and TLS
tls:
  email: admin@example.com
  http3: true
  staging: false
  porkbun:
    zone: example.com
    api_key: ${PORKBUN_API_KEY}
    secret_api_key: ${PORKBUN_SECRET_API_KEY}

encryption_key_file: /run/secrets/key # 32 bytes, base64 (`openssl rand -base64 32`); or encryption_key
# Required only when a forge has an OAuth app. Encrypts stored forge OAuth tokens.

oidc:
  audience: https://pages.example.com # default: public_url

forges:
  - host: github.com
    type: github
    oauth:
      client_id: Iv1.abc
      client_secret_file: /run/secrets/github
    # url defaults to https://<host> and must be reachable by browsers: login and links to the forge use it.
    # api_url defaults per type (api.github.com, <url>/api/v3 for GHES,
    # <url>/api/v4 for GitLab, <url>/api/v1 for Forgejo/Gitea).
    # oidc_issuer defaults per type:
    #   github.com → https://token.actions.githubusercontent.com
    #   GHES       → https://<host>/_services/token
    # oauth.device_flow: false forces the browser login (default: on for GitHub and GitLab)
  - host: gitlab.company.com
    type: gitlab
    oauth: { client_id: '...', client_secret_file: /run/secrets/gitlab }
    # oidc_issuer defaults to https://gitlab.company.com
  - host: codeberg.org
    type: forgejo # oidc_issuer defaults to https://codeberg.org/api/actions (Forgejo ≥ 15)
    oauth: { client_id: '...', client_secret_file: /run/secrets/codeberg }
  - host: git.old-company.com
    type: gitea
    oauth: { client_id: '...', client_secret_file: /run/secrets/gitea }
    oidc: false # instance can't issue CI identity tokens → project tokens only

limits:
  max_upload_size: 500MiB
  max_extracted_size: 2GiB
  max_files: 50000 # regular file entries and directories, including implicit parents
  max_file_size: 100MiB
  max_path_length: 1024

production:
  keep_deployments: 3

previews:
  ttl: 14d # without update → deleted

web:
  enabled: true # management dashboard, dashboard OAuth and management cookies

sessions:
  ttl: 2160h # 90 days for each CLI or browser management login

domains:
  recheck_interval: 6h # DNS re-verification of custom domains
  detach_after: 7d # a verified domain whose DNS keeps failing this long is detached
  max_per_project: 5 # custom domains one project can claim
  server_addresses: [203.0.113.10] # for TXT+A verification; default: resolve base_domain

gc:
  interval: 10m # preview TTL, retention, orphaned files

log:
  format: text # text | json
  level: info # debug | info | warn | error
```

A forge of `type: fake` exists for development and tests only (the in-repo fake forge).

The `web.enabled` setting controls management only. When false it leaves the text root, CLI browser OAuth and viewer sign-in available. Dashboard access defaults to enabled in the completed release.

There's **no repo allowlist in the server config**. Which repos may deploy is decided by enabled namespaces, which accounts manage through the CLI ([Accounts & permissions](02-accounts-and-permissions.md)).

### TLS settings

Outside [local HTTP mode](#local-http-mode), the server requires HTTPS, a contact email, explicit Porkbun zone and both credentials. The zone must equal or contain the base on a label boundary. Map TCP 80/443 to the non-root listeners. Keep the internal listener private. Invalid or missing settings fail startup. Provider outages degrade readiness without invalidating configuration.

`tls.http3` defaults to true. The server binds UDP on `https_listen` and advertises the port from `public_url` (443 by default). Forward that UDP port to the HTTPS listener for every host, including custom domains. For example, with `public_url: https://pages.example.com:9443`, even custom domains served on TCP 443 advertise UDP 9443. If the UDP socket cannot bind, startup fails. Set `tls.http3: false` to use TCP only.

`tls.staging` defaults to false. It selects Let's Encrypt staging with separate storage and untrusted certificates. Challenge selection, renewal policy, five-minute provisioning deadline, reconciliation and compression are built in. See [managed TLS](10-managed-tls.md).

### Local HTTP mode

The server runs over plain HTTP when `base_domain` is `localhost` or ends in `.localhost`, for example `pages.localhost`. It then serves sites and the API on `listen`, ignores `https_listen`, uses no ACME or Porkbun, and may sit behind local Caddy with an `https` `public_url`. A `tls` section is an error in this mode.

Every other base domain requires the `tls` section and an `https` `public_url`. No setting turns TLS off, so a public server can't end up on plain HTTP by accident.

## 5.2 Repo config: `forge-pages.yml`

This file is optional. It's read from the repository root by the CLI (override with `--config`), sent with the deployment, and validated by the server. Unknown keys are an error (to catch typos).

```yaml
# ── project-level: applied on production deploys only ───────────
name: docs # override the default project name (<repo>, or <repo>-<owner> if taken)
domains: # custom domains (each verified via DNS); the first becomes primary when TLS is ready
  - docs.tool.com
  - www.docs.tool.com
# domain: docs.tool.com # shorthand for a single domain; don't set both

# ── deployment-level: stored per deployment (previews use their own) ──
spa: false # unknown extension-less paths → /index.html (200)
clean_urls: true # /about → /about.html
not_found: 404.html # custom 404 page, relative to site root

redirects: # first match wins
  - from: /blog/*
    to: /posts/:splat
    status: 301 # 301 | 302 | 307 | 308
  - from: /old-page
    to: https://example.org/new
    status: 302

headers: # all matching rules apply, later rules win per header
  - for: /assets/*
    set:
      Cache-Control: public, max-age=31536000, immutable
  - for: /*
    set:
      X-Frame-Options: DENY
```

Rules:

- Patterns support a trailing `*` (captured as `:splat`) and `:name` path segments.
- `headers` can't set hop-by-hop headers, `Set-Cookie`, or `Content-Length`.
- The build output directory is **not** part of the repo config. It's the CLI argument (`git pages deploy ./dist`) or the wrapper's `dir` input.

## Planned viewer settings

All fields are optional. These defaults apply to [environment protection](11-protection.md) when shipped.

```yaml
access:
  production:
    default: public
  previews:
    default: public
  sessions:
    password: 7d
    oauth: 7d
  password_attempts:
    per_ip_and_policy_per_minute: 5
    per_ip_per_minute: 30
  trusted_proxies: [] # IP addresses or CIDR prefixes, e.g. [127.0.0.1, 10.0.0.0/8]
```

Only `public` and `private` are valid server defaults. Reject password defaults and allowed-mode lists. Session durations and attempt limits must be positive. `trusted_proxies` lists the reverse proxies whose `X-Forwarded-For` names the client the limits on sign-ins, passwords and logins count; each entry must be an IP address or CIDR prefix. Empty means the TCP peer is the client. Reject access settings in repo config. A server default change applies to all inheriting environments without redeployment.
