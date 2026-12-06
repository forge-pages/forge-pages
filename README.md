# git-pages

A self-hosted, forge-agnostic alternative to GitHub Pages, with **preview environments for every pull request**.

- **Works with GitHub, GitLab and Forgejo/Gitea.** That covers github.com and GitHub Enterprise Server, gitlab.com and self-managed GitLab, and Codeberg or your own Forgejo. Any other CI can use deploy tokens.
- **No secrets in CI.** Pipelines authenticate with the OIDC identity token the forge already issues to every job. A static deploy token is available as a fallback.
- **Previews per PR/MR.** For example `pr-42.docs-acme.pages.example.com`. The URL is posted as a sticky comment on the PR (and shown in the GitLab MR widget). Previews are cleaned up when the PR closes.
- **Your CI builds, git-pages serves.** The server never clones repos or runs builds. It receives a tarball and serves it.
- **Simple to run.** One Go binary, one SQLite file and one data directory, behind Caddy.
- **No web UI (for now).** A CLI for pipelines, the same CLI for humans, and one server config file.

> **Status: pre-1.0, implementation in progress.** Expect breaking changes until `1.0.0`. The spec lives in [`docs/spec/`](docs/spec/README.md).

## How it works

```
 ┌──────────── your forge (GitHub / GitLab / Forgejo) ─────────────┐
 │  push to main / open PR  ──►  CI job: build site                │
 │                               git-pages deploy ./dist           │
 │                                 │  OIDC token + site.tar.gz     │
 └─────────────────────────────────┼───────────────────────────────┘
                                   ▼
          ┌─────── Caddy (TLS, on-demand certs) ───────┐
          │                                            │
          ▼                                            │
   git-pages server  ── verifies token against forge JWKS
     │  SQLite (accounts, namespaces, projects)
     │  /data/deployments/…  (extracted sites)
     ▼
   docs-acme.pages.example.com          ← production (main)
   pr-42.docs-acme.pages.example.com    ← preview for PR #42
   docs.tool.com                        ← custom domain → production
```

1. An **admin** runs the server. The first person to log in becomes admin, and invites everyone else.
2. A user logs in with their forge account (`git pages login`). Every repo they own can now deploy. They can also enable orgs or groups they administer.
3. A repo adds one CI step. Pushes to the production branch go live. PRs get a preview and a comment.

Who may manage a project is decided **live by the forge**. If you can push to the repo, you can manage its previews. git-pages keeps no ACLs of its own.

## Quick look

**Install** (Linux/macOS): `curl -fsSL https://github.com/git-pages/git-pages/releases/latest/download/install.sh | sh`

**CLI**: installed as `git-pages`, so it works as a git subcommand, with `gp` as an optional short name:

```sh
git pages login                         # or: gp login
git pages namespace enable github.com/acme
git pages preview list docs-acme
git pages tui                           # browse and manage everything in a terminal UI
```

**GitHub Actions**

```yaml
permissions: { contents: read, id-token: write, pull-requests: write }
steps:
  - run: npm ci && npm run build
  - uses: git-pages/action@v1
    with:
      server: https://pages.example.com
      dir: dist
```

**GitLab CI**

```yaml
include:
  - component: $CI_SERVER_FQDN/git-pages/ci/deploy@1
    inputs:
      server: https://pages.example.com
      dir: public
```

**Repo config (optional)**: `git-pages.yml`

```yaml
domain: docs.tool.com
spa: true
```

## Documentation

- Guides: [operator](docs/guides/operator.md) · [forge setup](docs/guides/forges.md) · [CI](docs/guides/ci.md) · [troubleshooting](docs/guides/troubleshooting.md)
- [Self-hosting with docker compose](infrastructure/README.md)
- [Specification](docs/spec/README.md)
- [Implementation plan](docs/IMPLEMENTATION-PLAN.md)
- [Glossary](GLOSSARY.md)
- [Architecture decision records](docs/adr/)
- [Developer guide](.github/DEVELOPER.md) · [Contributing](.github/CONTRIBUTING.md)

## License

[MIT](LICENSE)
