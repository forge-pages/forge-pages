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
    # Fork PRs get no CI identity token, so they can't deploy a preview.
    if: github.event_name == 'push' || github.event.pull_request.head.repo.full_name == github.repository
    environment:
      name: ${{ github.event_name == 'pull_request' && format('pr-{0}', github.event.pull_request.number) || 'production' }}
      url: ${{ steps.pages.outputs.url }}
    steps:
      - uses: actions/checkout@v7
      - run: npm ci && npm run build
      - id: pages
        uses: forge-pages/action@v0
        with:
          server: https://pages.example.com
          dir: dist
```

The `environment` block links each run to a GitHub deployment with the site's URL. GitHub needs the name before the job starts, so it's derived from the event; only `url` can come from the action's outputs. Every PR creates its own `pr-<n>` environment in the repository settings; use a fixed name such as `preview` to avoid that. Protection rules on `production` (required reviewers, deployment branches) apply before the deploy runs.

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

Forgejo 15 tokens carry no repository IDs, so the server looks the repository up by path; that works for public repositories. Private repositories on such versions, and instances that can't issue CI identity tokens, use a project token with a deploy scope: `token: ${{ secrets.FORGE_PAGES_TOKEN }}`.

> **Never** run this action in `pull_request_target` workflows: they run untrusted PR code with the base repository's credentials.

## Inputs

| Input         | Default           | Description                                                                 |
| ------------- | ----------------- | --------------------------------------------------------------------------- |
| `server`      | — (required)      | forge-pages server URL                                                      |
| `dir`         | `.`               | Directory with the built site                                               |
| `config`      | `forge-pages.yml` | Repo config path                                                            |
| `comment`     | `true`            | Upsert the sticky preview comment                                           |
| `token`       | —                 | Project token fallback (`fp_…`)                                             |
| `production`  | `false`           | Force a production deploy (the server still enforces the production branch) |
| `preview`     | —                 | Force a preview number (project tokens only)                                |
| `audience`    | server URL        | OIDC audience to request                                                    |
| `version`     | `latest`          | CLI version, or `local` to build from the workspace                         |
| `forge-token` | `github.token`    | Token for the preview comment                                               |

## Outputs

`url`, `project`, `environment` (`production` or `pr-<n>`), `access` (`public`, `private` or `password`).

The preview comment and job summary say how a protected preview is accessed. They never contain a password, token or sign-in code.
