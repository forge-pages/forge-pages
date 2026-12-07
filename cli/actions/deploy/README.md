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
    types: [opened, synchronize, reopened]

permissions:
  contents: read
  id-token: write # CI identity token
  pull-requests: write # preview comment

concurrency:
  group: pages-${{ github.event.pull_request.number || github.ref }}
  cancel-in-progress: true

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: npm ci && npm run build
      - uses: forge-pages/action@v0
        with:
          server: https://pages.example.com
          dir: dist
```

The action doesn't delete previews: they expire after the server's preview TTL (default 14 days without an update), or a human deletes them with `git pages preview delete <project> <n>`.

## Forgejo (≥ 15)

Forgejo enables CI identity tokens with `enable-openid-connect: true` on the job (forgejo-runner ≥ 12.5). Mirror the action into a repository accessible to your runners.

```yaml
jobs:
  deploy:
    runs-on: docker
    enable-openid-connect: true
    steps:
      - uses: https://forgejo.example.com/acme/forge-pages-action@v0
        with:
          server: https://pages.example.com
          dir: dist
```

Forgejo 15 tokens carry no repository IDs, so the server looks the repository up by path; that works for public repositories. Private repositories on such versions, and instances that can't issue CI identity tokens, use a deploy token: `token: ${{ secrets.FORGE_PAGES_TOKEN }}`.

> **Never** run this action in `pull_request_target` workflows: they run untrusted PR code with the base repository's credentials.

## Inputs

| Input         | Default           | Description                                                                 |
| ------------- | ----------------- | --------------------------------------------------------------------------- |
| `server`      | — (required)      | forge-pages server URL                                                      |
| `dir`         | `.`               | Directory with the built site                                               |
| `config`      | `forge-pages.yml` | Repo config path                                                            |
| `comment`     | `true`            | Upsert the sticky preview comment                                           |
| `token`       | —                 | Deploy token fallback (`fp_…`)                                              |
| `production`  | `false`           | Force a production deploy (the server still enforces the production branch) |
| `preview`     | —                 | Force a preview number (deploy tokens only)                                 |
| `audience`    | server URL        | OIDC audience to request                                                    |
| `version`     | `latest`          | CLI version, or `local` to build from the workspace                         |
| `forge-token` | `github.token`    | Token for the preview comment                                               |

## Outputs

`url`, `project`, `environment` (`production` or `pr-<n>`).
