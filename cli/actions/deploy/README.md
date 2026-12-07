# forge-pages deploy action

Composite action for **GitHub Actions** and **Forgejo/Gitea Actions** that deploys a built static site to a [forge-pages](https://github.com/forge-pages/forge-pages) server. Pushes to the production branch update production; pull requests get a `pr-<n>` preview and a sticky comment.

All logic lives in `forge-pages deploy`; this action installs the CLI and passes inputs through.

## GitHub Actions

```yaml
name: pages
on:
  push:
    branches: [main]
  pull_request:
    types: [opened, synchronize, reopened, closed]

permissions:
  contents: read
  id-token: write # CI identity token
  pull-requests: write # preview comment

concurrency:
  group: pages-${{ github.event.pull_request.number || github.ref }}
  cancel-in-progress: true

jobs:
  deploy:
    if: github.event.action != 'closed'
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: npm ci && npm run build
      - uses: forge-pages/action@v0
        with:
          download-token: ${{ secrets.FORGE_PAGES_DOWNLOAD_TOKEN }}
          server: https://pages.example.com
          dir: dist

  cleanup:
    if: github.event.action == 'closed' && github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    permissions: {}
    steps:
      - uses: forge-pages/action@v0
        if: env.FORGE_PAGES_TOKEN != ''
        env:
          FORGE_PAGES_TOKEN: ${{ secrets.FORGE_PAGES_PREVIEW_TOKEN }}
        with:
          download-token: ${{ secrets.FORGE_PAGES_DOWNLOAD_TOKEN }}
          server: https://pages.example.com
          delete: 'true'
          token: ${{ env.FORGE_PAGES_TOKEN }}
          comment: 'false'
```

For GitHub cleanup, create a preview-only deploy token with `git pages token create github.com/<owner>/<repo>` and store it as the `FORGE_PAGES_PREVIEW_TOKEN` repository secret. GitHub uses the base branch ref on merge, so the cleanup job uses the deploy token to authorize the PR number from the event payload. Previews expire on schedule if the cleanup token is unavailable.

Set `FORGE_PAGES_DOWNLOAD_TOKEN` to a GitHub token with Contents read access to `forge-pages/forge-pages`. The composite action uses `gh` to download private release assets.

## Forgejo (≥ 15)

Forgejo enables CI identity tokens with `enable-openid-connect: true` on the job (forgejo-runner ≥ 12.5). Mirror the action into a repository accessible to your runners and install `gh` on runners that fetch private CLI releases.

```yaml
jobs:
  deploy:
    runs-on: docker
    enable-openid-connect: true
    steps:
      - uses: https://forgejo.example.com/acme/forge-pages-action@v0
        with:
          download-token: ${{ secrets.FORGE_PAGES_DOWNLOAD_TOKEN }}
          server: https://pages.example.com
          dir: dist
```

Forgejo 15 tokens carry no repository IDs, so the server looks the repository up by path; that works for public repositories. Private repositories on such versions, and instances that can't issue CI identity tokens, use a deploy token: `token: ${{ secrets.FORGE_PAGES_TOKEN }}`.

> **Never** run this action in `pull_request_target` workflows: they run untrusted PR code with the base repository's credentials.

## Inputs

| Input            | Default           | Description                                                                 |
| ---------------- | ----------------- | --------------------------------------------------------------------------- |
| `server`         | — (required)      | forge-pages server URL                                                      |
| `dir`            | `.`               | Directory with the built site                                               |
| `delete`         | `false`           | Delete this PR's preview (for `pull_request: closed`)                       |
| `config`         | `forge-pages.yml` | Repo config path                                                            |
| `comment`        | `true`            | Upsert the sticky preview comment                                           |
| `token`          | —                 | Deploy token fallback (`fp_…`)                                              |
| `production`     | `false`           | Force a production deploy (the server still enforces the production branch) |
| `preview`        | —                 | Force a preview number (deploy tokens only)                                 |
| `audience`       | server URL        | OIDC audience to request                                                    |
| `version`        | `latest`          | CLI version, or `local` to build from the workspace                         |
| `download-token` | —                 | GitHub token with Contents read access for private CLI releases             |
| `forge-token`    | `github.token`    | Token for the preview comment                                               |

## Outputs

`url`, `project`, `environment` (`production` or `pr-<n>`).
