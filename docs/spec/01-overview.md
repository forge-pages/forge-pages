# 1. Overview

## Problem

GitHub Pages is tied to GitHub, has no pull-request previews, and can't be self-hosted. GitLab Pages is tied to GitLab. Netlify, Vercel and Cloudflare Pages offer previews but are SaaS. People running their own forges (Forgejo, self-managed GitLab), or mixing several, have no simple self-hosted option that works the same everywhere.

## Goals

1. **Self-hosted static hosting** for sites built in a forge's CI.
2. **Preview environments for every PR/MR**, announced by a comment and removed after the configured TTL or by an explicit cleanup. GitLab CI cleans up previews when the MR closes.
3. **Forge-agnostic.** GitHub (.com + GHES), GitLab (.com + self-managed) and Forgejo/Gitea are first-class in v1.
4. **OIDC for deployments** where the forge supports it. Repo-scoped project tokens cover forges without OIDC.
5. **Really simple to operate.** One production server binary, one config file and one data directory.
6. **[Access protection](11-protection.md)** for production and previews. A dedicated embedded application handles viewer login.
7. **[Web management](12-web-management.md)** with the same human operations as the TUI and a shared [API contract](13-api-contract.md).

## Non-goals (v1)

- Building sites. CI builds; the server only stores and serves ([ADR-0001](../adr/0001-ci-builds-server-serves.md)).
- Server-side code (functions, edge workers, SSR).
- High availability / multi-node. v1 is a single node.
- Email (invites are codes handed over out-of-band).
- Branch previews other than PRs/MRs.

## Architecture

```
CI and browsers ── HTTPS ──► forge-pages-server ──► SQLite + /data/deployments
                                   │
                                   ├── CertMagic ──► Let's Encrypt + /data/tls
                                   └── DNS management ──► Porkbun
```

### Components

| Component            | Responsibility                                                                                                                                           |
| -------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `forge-pages` CLI    | CI uploads, preview comments, human commands and TUI.                                                                                                    |
| `forge-pages-server` | Embedded management and viewer applications, HTTPS, API, host routing, OAuth, OIDC, activation, garbage collection and [managed TLS](10-managed-tls.md). |
| SQLite               | Accounts, identities, invites, namespaces, projects, claims, deployments, tokens, sessions, TLS requirements and pending cleanup.                        |
| Data directory       | Database, deployment files, upload staging and private TLS storage.                                                                                      |
| CI wrappers          | GitHub/Forgejo action and GitLab component around the CLI.                                                                                               |
| Local Caddy          | Development HTTPS with a local CA. Production terminates TLS in Go ([ADR-0004](../adr/0004-managed-tls.md)).                                             |

### Lifecycle at a glance

1. The operator configures Porkbun and starts the server, then **completes the first management login to become admin** ([ADR-0008](../adr/0008-first-login-becomes-admin.md)).
2. The admin creates **invites**. Invitees log in with a forge account, which links a **forge identity**. Their personal **namespace** is enabled automatically.
3. Users enable org/group namespaces they administer on the forge.
4. Any repo in an enabled namespace can deploy from CI without anything set up first. Unless an admin registered it earlier, the first authorized, validated upload registers the **project** before waiting for TLS. It can exist without an active deployment.
5. Pushes to the **production branch** update production. PRs create or update `pr-<n>` previews and the **preview comment**.
6. Previews expire through a TTL garbage collector. Humans can delete them earlier, and GitLab deletes them when the MR closes.
