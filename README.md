# forge-pages

<p align="center">
  <img src="docs/branding/logo.png" alt="forge-pages logo" width="144">
</p>

A self-hosted, forge-agnostic alternative to GitHub Pages, with **preview environments for every pull request**.

- **Works with GitHub, GitLab and Forgejo/Gitea.** That covers github.com and GitHub Enterprise Server, gitlab.com and self-managed GitLab, and Codeberg or your own Forgejo. Any other CI can use project tokens.
- **OIDC for deployments.** Pipelines can authenticate with CI identity tokens. A repo-scoped project token is available for forges without OIDC.
- **Previews per PR/MR.** For example `pr-42.docs.pages.example.com`. The URL is posted as a sticky comment on the PR (and shown in the GitLab MR widget). Previews are cleaned up when the PR closes.
- **Your CI builds, forge-pages serves.** The server never clones repos or runs builds. It receives a tarball and serves it.
- **Simple to run.** One server binary, one SQLite file and one data directory.
- **Public, private or password protected.** Production and previews are [protected independently](docs/guides/protection.md): visitors sign in with the repository's forge, or enter a shared password. Until you run the protection release, all deployments are public, including previews from private repositories.

> **Status: pre-1.0, implementation in progress.** Expect breaking changes until `1.0.0`. The spec lives in [`docs/spec/`](docs/spec/README.md).

## Management

Open the server URL to sign in with a forge, register a project, inspect deployments and manage access. The first management login claims an empty instance. Claim it before exposing the server publicly. Subsequent accounts need an invite. See the [management guide](docs/guides/management.md) for dashboard, CLI and TUI workflows. CI still builds and uploads sites. The [API migration](docs/spec/13-api-contract.md) requires upgrading the CLI and server together. The repository tracks implementation in `WEB_PLAN.md`.

## How it works

The diagram shows the [agreed HTTPS design](docs/spec/10-managed-tls.md). The current implementation still uses Caddy in production. See the [operator upgrade procedure](docs/guides/operator.md#first-upgrade-to-managed-tls) for the transition.

```
   GitHub / GitLab / Forgejo
     │  CI builds site and uploads archive with OIDC token
     ▼
   forge-pages-server (HTTPS, HTTP/2, gzip + zstd)
     ├── CertMagic → Let's Encrypt
     ├── Porkbun → project DNS and wildcard challenges
     ├── SQLite → projects, domains and deployment metadata
     ├── /data/tls → certificate storage
     └── /data/deployments → published sites

   docs.pages.example.com          ← production (main)
   pr-42.docs.pages.example.com    ← preview for PR #42
   docs.tool.com                        ← custom domain → production
   www.docs.tool.com                    ← 302 → docs.tool.com
```

1. An **admin** runs the server. The first person to log in becomes admin, and invites everyone else.
2. A user logs in with their forge account (`git pages login`). Every repo they own can now deploy. They can also enable orgs or groups they administer.
3. A repo adds one CI step. Pushes to the production branch go live. PRs get a preview and a comment.

Who may manage a project is decided **live by the forge**. If you can push to the repo, you can manage its previews. forge-pages keeps no ACLs of its own.

## Quick look

**Install** on Linux or macOS:

```sh
curl -fsSL https://github.com/forge-pages/forge-pages/releases/latest/download/install.sh | sh
```

**CLI** works as `forge-pages`, `fp`, or `git pages`. The installer and release archives include the executable Git uses for the subcommand.

```sh
git pages login                         # or: fp login
git pages namespace enable github.com/acme
git pages preview list docs
git pages tui                           # browse and manage everything in a terminal UI
```

**GitHub Actions**

```yaml
permissions: { contents: read, id-token: write, pull-requests: write }
steps:
  - run: npm ci && npm run build
  - uses: forge-pages/action@v0
    with:
      server: https://pages.example.com
      dir: dist
```

**GitLab CI**

If you publish `cli/ci/gitlab` as a GitLab component, substitute your component's repository in the example below.

```yaml
include:
  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.5.0
    inputs:
      server: https://pages.example.com
      dir: public
```

**Repo config (optional)**: `forge-pages.yml`

```yaml
domains: [docs.tool.com, www.docs.tool.com] # the first becomes primary when ready
spa: true
```

## Documentation

- Guides: [operator](docs/guides/operator.md) · [forge setup](docs/guides/forges.md) · [CI](docs/guides/ci.md) · [custom domains](docs/guides/custom-domains.md) · [troubleshooting](docs/guides/troubleshooting.md)
- [Self-hosting with docker compose](infrastructure/README.md)
- [Specification](docs/spec/README.md)
- [OpenAPI reference](openapi/forge-pages.yaml)
- [Glossary](GLOSSARY.md)
- [Architecture decision records](docs/adr/)
- [Developer guide](.github/DEVELOPER.md) · [Contributing](.github/CONTRIBUTING.md)

## License

[MIT](LICENSE)
