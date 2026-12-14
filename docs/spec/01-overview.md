# 1. Overview

## Problem

GitHub Pages is tied to GitHub, has no pull-request previews, and can't be self-hosted. GitLab Pages is tied to GitLab. Netlify, Vercel and Cloudflare Pages offer previews but are SaaS. People running their own forges (Forgejo, self-managed GitLab), or mixing several, have no simple self-hosted option that works the same everywhere.

## Goals

1. **Self-hosted static hosting** for sites built in a forge's CI.
2. **Preview environments for every PR/MR**, announced by a comment and removed after the configured TTL or by an explicit cleanup. GitLab CI cleans up previews when the MR closes.
3. **Forge-agnostic.** GitHub (.com + GHES), GitLab (.com + self-managed) and Forgejo/Gitea are first-class in v1.
4. **OIDC for deployments** where the forge supports it. Repo-scoped deploy tokens cover forges without OIDC.
5. **Really simple to operate.** One binary, one config file, one data directory, and one reverse proxy.
6. **No web UI required.** CI uses the CLI, humans use the same CLI, and the PR comment / MR widget acts as the UI.

## Non-goals (v1)

- Building sites. CI builds; the server only stores and serves ([ADR-0001](../adr/0001-ci-builds-server-serves.md)).
- Private / access-controlled sites (see [roadmap](09-roadmap.md)).
- A web dashboard. The decision is deferred; the API must allow one later.
- Server-side code (functions, edge workers, SSR).
- High availability / multi-node. v1 is a single node.
- Email (invites are codes handed over out-of-band).
- Branch previews other than PRs/MRs.

## Architecture

```
CI job ── forge-pages deploy ──HTTPS──► Caddy ──► forge-pages server ──► SQLite
                                        ▲             │
browser ── *.pages.example.com ─────────┘             └──► /data/deployments/<id>/…
browser ── docs.tool.com (custom) ──────┘
                                   Caddy ──ask──► forge-pages internal listener
                                                  ("may I issue a cert for X?")
```

### Components

| Component            | Description                                                                                                                                                                                                                                               |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `forge-pages` binary | A single Go binary. `git pages server` runs the server. All other subcommands are the CLI (for CI and humans).                                                                                                                                            |
| Server               | HTTP API (`/api/v1`), static file serving by `Host` header, OIDC verification, forge OAuth login, TLS `ask` endpoint, preview garbage collector.                                                                                                          |
| SQLite DB            | Accounts, forge identities, invites, enabled namespaces, projects, name bindings, custom domains, deployments metadata, deploy tokens, sessions.                                                                                                          |
| Data dir             | Extracted deployment files, one directory per deployment.                                                                                                                                                                                                 |
| Caddy                | Reference reverse proxy. It terminates TLS with one DNS-01 wildcard certificate for the base domain's sites, and on-demand certificates for custom domains gated by the server's `ask` endpoint ([ADR-0004](../adr/0004-tls-via-reverse-proxy-caddy.md)). |
| CI wrappers          | GitHub/Forgejo composite action and GitLab CI/CD component. These are thin shells around `git pages deploy`.                                                                                                                                              |

### Lifecycle at a glance

1. The operator starts the server behind Caddy, then **logs in first to become admin** ([ADR-0008](../adr/0008-first-login-becomes-admin.md)).
2. The admin creates **invites**. Invitees log in with a forge account, which links a **forge identity**. Their personal **namespace** is enabled automatically.
3. Users enable org/group namespaces they administer on the forge.
4. Any repo in an enabled namespace can deploy from CI without anything set up first. The first successful deploy creates the **project**.
5. Pushes to the **production branch** update production. PRs create or update `pr-<n>` previews and the **preview comment**.
6. Previews expire through a TTL garbage collector. Humans can delete them earlier, and GitLab deletes them when the MR closes.
