# 7. CI integrations

All logic lives in `git pages deploy`. The wrappers only install the CLI and pass inputs through ([ADR-0006](../adr/0006-cli-posts-preview-comments.md) covers comments).

## 7.1 Preview comment

- The CLI posts **one sticky comment per PR**. It finds its earlier comment by a hidden marker `<!-- forge-pages:preview -->` and edits it in place.
- Content: preview URL, commit SHA, deploy time, and for production-relevant changes (`name`, `domain` in the repo config) a note that they only take effect after merging.
- On preview deletion, the comment is edited to say the preview was removed.
- The CLI uses the CI's own forge token. A missing token or insufficient permission produces a **warning, not a failure**.

| Forge         | Token used                                                                | Notes                                                                           |
| ------------- | ------------------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| GitHub        | `GITHUB_TOKEN` (`pull-requests: write`)                                   | Fork PRs: no OIDC, so no preview (see [Security](08-security.md)).              |
| Forgejo/Gitea | automatic job token                                                       | Same workflow syntax as GitHub.                                                 |
| GitLab        | `FORGE_PAGES_GITLAB_TOKEN` (project access token, `api` scope, Reporter+) | Optional. Without it, the MR widget still shows the link via `environment:url`. |

## 7.2 GitHub Actions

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

Action inputs include `server` (required), `dir`, `delete`, `config`, `comment` (default `true`), `token` (deploy token fallback), `version` (CLI version), and `download-token` (GitHub Contents read access for private releases). Outputs are `url`, `project`, and `environment`.

## 7.3 Forgejo / Gitea Actions

Same as GitHub, with `runs-on` adjusted to the instance's runner labels, with one difference: **Forgejo (≥ 15) enables CI identity tokens with a key instead of `permissions: id-token: write`**:

```yaml
on:
  push: { branches: [main] }
  pull_request: { types: [opened, synchronize, reopened, closed] }
jobs:
  deploy:
    if: github.event.action != 'closed' # Forgejo supports the github.* context
    runs-on: docker
    enable-openid-connect: true # Forgejo ≥ 15 with forgejo-runner ≥ 12.5
    steps:
      - uses: actions/checkout@v4
      - run: npm ci && npm run build
      - uses: https://forgejo.example.com/acme/forge-pages-action@v0
        with:
          download-token: ${{ secrets.FORGE_PAGES_DOWNLOAD_TOKEN }}
          server: https://pages.example.com
          dir: dist
```

- Set `enable-openid-connect` per job. Runners before v12.5 reject the key ("Unknown Property"); the workflow-level form needs runner ≥ v12.10.
- **Forgejo 15 tokens carry no IDs** (verified against a real token): only `repository`, `repository_owner`, `ref`, `sha`, `event_name`, … and `sub: repo:<owner>/<repo>:ref:<ref>`. The server then looks the repository up **anonymously** on the forge by path to get its repository and owner IDs, and binds by those. Consequences: it works for **public** repositories; private repositories need a deploy token on such versions. IDs are never derived from names. If a future Forgejo adds `repository_id`/`repository_owner_id` claims, they are used directly.
- Gitea versions that support OIDC use GitHub's `permissions: id-token: write` syntax.
- Operators can mirror the composite action to their Forgejo instance. The runner needs `gh` and GitHub read access if it downloads private CLI releases.
- If the instance can't issue CI identity tokens, set `token: ${{ secrets.FORGE_PAGES_TOKEN }}` instead.
- Never enable OIDC in `pull_request_target` workflows. The Forgejo docs warn that untrusted PR code can request tokens there.

## 7.4 GitLab CI

Via a CI/CD component:

```yaml
include:
  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.1.0
    inputs:
      server: https://pages.example.com
      dir: public
      build_job: build # job producing `public/` as an artifact
```

What the component expands to (roughly):

```yaml
pages:deploy:
  image: ghcr.io/<org>/forge-pages-cli:0
  needs: [build]
  id_tokens:
    FORGE_PAGES_ID_TOKEN:
      aud: https://pages.example.com
  script:
    - forge-pages deploy public
  artifacts:
    reports:
      dotenv: forge-pages.env # provides FORGE_PAGES_URL
  environment:
    name: pages/$CI_COMMIT_REF_SLUG
    url: $FORGE_PAGES_URL
    on_stop: pages:stop
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH

pages:stop:
  image: ghcr.io/<org>/forge-pages-cli:0
  id_tokens:
    FORGE_PAGES_ID_TOKEN:
      aud: https://pages.example.com
  script:
    - forge-pages deploy --delete
  environment:
    name: pages/$CI_COMMIT_REF_SLUG
    action: stop
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
      when: manual
  allow_failure: true
```

GitLab stops the environment automatically when the MR is merged or closed, which runs `pages:stop`.

## 7.5 Generic CI (Woodpecker, Drone, Jenkins, …)

```sh
export FORGE_PAGES_SERVER=https://pages.example.com
export FORGE_PAGES_TOKEN=fp_…              # from `git pages token create …`
forge-pages deploy ./dist --production     # or: --preview "$PR_NUMBER"
```

There's no preview comment. The URL is printed to stdout (and as JSON with `--json`).
