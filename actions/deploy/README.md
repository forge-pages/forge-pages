# git-pages deploy action

Composite action for **GitHub Actions** and **Forgejo/Gitea Actions** that deploys a built static site to a [git-pages](https://github.com/git-pages/git-pages) server. Pushes to the production branch update production; pull requests get a `pr-<n>` preview and a sticky comment.

All logic lives in `git-pages deploy`; this action installs the CLI and passes inputs through.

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
      - uses: actions/checkout@v4
      - run: npm ci && npm run build
      - uses: git-pages/action@v1
        with:
          server: https://pages.example.com
          dir: dist

  cleanup:
    if: github.event.action == 'closed'
    runs-on: ubuntu-latest
    steps:
      - uses: git-pages/action@v1
        with:
          server: https://pages.example.com
          delete: true
```

## Forgejo (≥ 15)

Forgejo enables CI identity tokens with `enable-openid-connect: true` on the job (forgejo-runner ≥ 12.5) instead of `permissions: id-token: write`. Use the Codeberg mirror if the instance can't reach github.com:

```yaml
jobs:
  deploy:
    runs-on: docker
    enable-openid-connect: true
    steps:
      - uses: https://codeberg.org/git-pages/action@v1
        with: { server: https://pages.example.com, dir: dist }
```

Forgejo 15 tokens carry no repository IDs, so the server looks the repository up by path; that works for public repositories. Private repositories on such versions, and instances that can't issue CI identity tokens, use a deploy token: `token: ${{ secrets.GIT_PAGES_TOKEN }}`.

> **Never** run this action in `pull_request_target` workflows: they run untrusted PR code with the base repository's credentials.

## Inputs

| Input         | Default         | Description                                                                 |
| ------------- | --------------- | --------------------------------------------------------------------------- |
| `server`      | — (required)    | git-pages server URL                                                        |
| `dir`         | `.`             | Directory with the built site                                               |
| `delete`      | `false`         | Delete this PR's preview (for `pull_request: closed`)                       |
| `config`      | `git-pages.yml` | Repo config path                                                            |
| `comment`     | `true`          | Upsert the sticky preview comment                                           |
| `token`       | —               | Deploy token fallback (`gp_…`)                                              |
| `production`  | `false`         | Force a production deploy (the server still enforces the production branch) |
| `preview`     | —               | Force a preview number (deploy tokens only)                                 |
| `audience`    | server URL      | OIDC audience to request                                                    |
| `version`     | `latest`        | CLI version, or `local` to build from the workspace                         |
| `forge-token` | `github.token`  | Token for the preview comment                                               |

## Outputs

`url`, `project`, `environment` (`production` or `pr-<n>`).
