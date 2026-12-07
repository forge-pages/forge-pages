# CI setup

All CI integrations run `git pages deploy`; the wrappers only install the CLI and pass inputs. Before a repository can deploy, its **namespace must be enabled** on the server: personal namespaces are enabled at login, orgs/groups with `git pages namespace enable <host>/<org>` by an org owner.

The first deploy creates the project, named `<repo>-<owner>` (e.g. `docs-acme.pages.example.com`). Pushes to the **production branch** (default `main`, change with `git pages project set <name> --production-branch <b>`) update production; pull/merge requests deploy `pr-<n>` previews.

## GitHub Actions

See [`examples/workflows/github.yml`](../../examples/workflows/github.yml) and the [action README](../../cli/actions/deploy/README.md). Required permissions: `id-token: write` (CI identity token) and `pull-requests: write` (preview comment).

Set `FORGE_PAGES_DOWNLOAD_TOKEN` to a GitHub token with Contents read access to `forge-pages/forge-pages`. The action repository is available to repositories in the `forge-pages` organization. The download token is separate from the preview cleanup token.

For cleanup on merge or close, create a preview-only deploy token with `git pages token create github.com/<owner>/<repo>` and save it as the `FORGE_PAGES_PREVIEW_TOKEN` repository secret. GitHub's token uses the base branch ref on merge, so the cleanup job uses the deploy token to authorize the PR number from the event payload. The server's preview TTL covers skipped cleanup.

> ⚠️ **Never deploy from `pull_request_target` workflows.** They run with the base repository's credentials and secrets, and would let untrusted PR code deploy. Fork PRs get no CI identity token under `pull_request`, so they get no preview; that's intended.

## Forgejo / Gitea Actions

See [`examples/workflows/forgejo.yml`](../../examples/workflows/forgejo.yml). Mirror `cli/actions/deploy` into a repository your Forgejo runners can access, and install `gh` on the runner for private CLI downloads. Forgejo ≥ 15 enables CI identity tokens with `enable-openid-connect: true` on the job (forgejo-runner ≥ 12.5). Forgejo 15 tokens carry no repository IDs, so private repositories need a deploy token.

Instances without CI identity tokens: create a deploy token and pass `token: ${{ secrets.FORGE_PAGES_TOKEN }}`.

## GitLab CI

See [`examples/workflows/gitlab-ci.yml`](../../examples/workflows/gitlab-ci.yml) and the [component README](../../cli/ci/gitlab/README.md). The component declares `id_tokens: FORGE_PAGES_ID_TOKEN` with the server URL as audience, writes `FORGE_PAGES_URL` as a dotenv report (shown in the MR widget), and stops the environment when the MR closes.

The GitLab component needs a repository on your GitLab instance. Replace the sample path with that repository after publishing the component.

For a preview comment, add a CI/CD variable `FORGE_PAGES_GITLAB_TOKEN` (project access token, `api` scope, Reporter+). Without it, the deploy prints a warning and the MR widget still links the preview.

MR numbers are supplied by the CLI (GitLab tokens don't carry them), so a pipeline in the same project could overwrite another MR's preview. This requires write access to that project and is accepted.

## Generic CI (Woodpecker, Drone, Jenkins, …)

Use a deploy token:

```sh
git pages token create github.com/acme/docs                     # previews only
git pages token create github.com/acme/docs --allow-production --expires 365d
```

```sh
export FORGE_PAGES_SERVER=https://pages.example.com
export FORGE_PAGES_TOKEN=fp_…
forge-pages deploy ./dist --production          # or: --preview "$PR_NUMBER"
forge-pages deploy --delete --preview "$PR_NUMBER"
```

The URL is printed to stdout (JSON with `--json`). The CI image `ghcr.io/forge-pages/forge-pages-cli` has `sh`, `git` and the CLI. See [`examples/workflows/woodpecker.yml`](../../examples/workflows/woodpecker.yml).

## Outputs

| CI               | Where                                                                                  |
| ---------------- | -------------------------------------------------------------------------------------- |
| GitHub / Forgejo | step outputs `url`, `project`, `environment`, plus a job summary                       |
| GitLab           | `forge-pages.env`: `FORGE_PAGES_URL`, `FORGE_PAGES_PROJECT`, `FORGE_PAGES_ENVIRONMENT` |
| other            | stdout, or `--json`                                                                    |

## Repo config

An optional `forge-pages.yml` at the repository root configures serving (`spa`, `clean_urls`, `not_found`, `redirects`, `headers`) per deployment, so previews test changes. `name` and `domain` apply on production deploys only. Reference: [spec 5.2](../spec/05-configuration.md#52-repo-config-forge-pagesyml).

The CLI also reads `git-pages.yml` if `forge-pages.yml` is absent, and accepts old `GIT_PAGES_*` variables as a fallback for existing jobs.
