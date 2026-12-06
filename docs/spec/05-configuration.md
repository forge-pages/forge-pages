# 5. Configuration

## 5.1 Server config

Location: `/etc/git-pages/server.yml`, or `--config`. Every key can be overridden by an env var `GIT_PAGES_<PATH>` (e.g. `GIT_PAGES_PUBLIC_URL`). Secrets can be given as `*_file` to read from a file.

```yaml
public_url: https://pages.example.com   # API + login + default OIDC audience
base_domain: pages.example.com          # sites live under *.base_domain
listen: ":8080"                         # public HTTP (behind the proxy)
internal_listen: "127.0.0.1:8081"       # /tls/ask for Caddy; never expose
data_dir: /data                         # SQLite DB + deployments
encryption_key_file: /run/secrets/key   # encrypts stored forge OAuth tokens

oidc:
  audience: https://pages.example.com   # default: public_url

forges:
  - host: github.com
    type: github
    oauth:
      client_id: Iv1.abc
      client_secret_file: /run/secrets/github
    # oidc_issuer defaults per type:
    #   github.com → https://token.actions.githubusercontent.com
    #   GHES       → https://<host>/_services/token
  - host: gitlab.company.com
    type: gitlab
    oauth: { client_id: "...", client_secret_file: /run/secrets/gitlab }
    # oidc_issuer defaults to https://gitlab.company.com
  - host: codeberg.org
    type: forgejo                       # oidc_issuer defaults to https://codeberg.org/api/actions (Forgejo ≥ 15)
    oauth: { client_id: "...", client_secret_file: /run/secrets/codeberg }
  - host: git.old-company.com
    type: gitea
    oauth: { client_id: "...", client_secret_file: /run/secrets/gitea }
    oidc: false                         # instance can't issue CI identity tokens → deploy tokens only

limits:
  max_upload_size: 500MiB
  max_extracted_size: 2GiB
  max_files: 50000

production:
  keep_deployments: 3

previews:
  ttl: 720h                             # 30 days without update → deleted

sessions:
  ttl: 2160h                            # 90 days
```

There's **no repo allowlist in the server config**. Which repos may deploy is decided by enabled namespaces, which accounts manage through the CLI ([Accounts & permissions](02-accounts-and-permissions.md)).

## 5.2 Repo config: `git-pages.yml`

This file is optional. It's read from the repository root by the CLI (override with `--config`), sent with the deployment, and validated by the server. Unknown keys are an error (to catch typos).

```yaml
# ── project-level: applied on production deploys only ───────────
name: docs                 # override default <repo>-<owner> project name
domain: docs.tool.com      # custom domain (verified via DNS)

# ── deployment-level: stored per deployment (previews use their own) ──
spa: false                 # unknown extension-less paths → /index.html (200)
clean_urls: true           # /about → /about.html
not_found: 404.html        # custom 404 page, relative to site root

redirects:                 # first match wins
  - from: /blog/*
    to: /posts/:splat
    status: 301            # 301 | 302 | 307 | 308
  - from: /old-page
    to: https://example.org/new
    status: 302

headers:                   # all matching rules apply, later rules win per header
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
