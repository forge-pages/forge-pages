# CI setup

All CI integrations run `git pages deploy`; the wrappers only install the CLI and pass inputs. Before a repository can deploy, its **namespace must be enabled** on the server: personal namespaces are enabled at login, orgs/groups with `git pages namespace enable <host>/<org>` by an org owner.

The first deploy creates the project, named `<repo>-<owner>` (e.g. `docs-acme.pages.example.com`). Pushes to the **production branch** (default `main`, change with `git pages project set <name> --production-branch <b>`) update production; pull/merge requests deploy `pr-<n>` previews.

## GitHub Actions

See [`examples/workflows/github.yml`](../../examples/workflows/github.yml) and the [action README](../../actions/deploy/README.md). Required permissions: `id-token: write` (CI identity token) and `pull-requests: write` (preview comment).

> ⚠️ **Never deploy from `pull_request_target` workflows.** They run with the base repository's credentials and secrets, and would let untrusted PR code deploy. Fork PRs get no CI identity token under `pull_request`, so they get no preview; that's intended.

## Forgejo / Gitea Actions

See [`examples/workflows/forgejo.yml`](../../examples/workflows/forgejo.yml). Forgejo ≥ 15 enables CI identity tokens with `enable-openid-connect: true` on the job (forgejo-runner ≥ 12.5). Forgejo 15 tokens carry no repository IDs, so private repositories need a deploy token. Use the Codeberg mirror of the action (`https://codeberg.org/git-pages/action@v1`) if your runners can't reach github.com. The same `pull_request_target` warning applies; the Forgejo docs explicitly warn that untrusted code can request tokens there.

Instances without CI identity tokens: create a deploy token and pass `token: ${{ secrets.GIT_PAGES_TOKEN }}`.

## GitLab CI

See [`examples/workflows/gitlab-ci.yml`](../../examples/workflows/gitlab-ci.yml) and the [component README](../../ci/gitlab/README.md). The component declares `id_tokens: GIT_PAGES_ID_TOKEN` with the server URL as audience, writes `GIT_PAGES_URL` as a dotenv report (shown in the MR widget), and stops the environment when the MR closes.

For a preview comment, add a CI/CD variable `GIT_PAGES_GITLAB_TOKEN` (project access token, `api` scope, Reporter+). Without it, the deploy prints a warning and the MR widget still links the preview.

MR numbers are supplied by the CLI (GitLab tokens don't carry them), so a pipeline in the same project could overwrite another MR's preview. This requires write access to that project and is accepted.

## Generic CI (Woodpecker, Drone, Jenkins, …)

Use a deploy token:

```sh
git pages token create github.com/acme/docs                     # previews only
git pages token create github.com/acme/docs --allow-production --expires 365d
```

```sh
export GIT_PAGES_SERVER=https://pages.example.com
export GIT_PAGES_TOKEN=gp_…
git-pages deploy ./dist --production          # or: --preview "$PR_NUMBER"
git-pages deploy --delete --preview "$PR_NUMBER"
```

The URL is printed to stdout (JSON with `--json`). The CI image `ghcr.io/git-pages/git-pages-cli` has `sh`, `git` and the CLI. See [`examples/workflows/woodpecker.yml`](../../examples/workflows/woodpecker.yml).

## Outputs

| CI               | Where                                                                          |
| ---------------- | ------------------------------------------------------------------------------ |
| GitHub / Forgejo | step outputs `url`, `project`, `environment`, plus a job summary               |
| GitLab           | `git-pages.env`: `GIT_PAGES_URL`, `GIT_PAGES_PROJECT`, `GIT_PAGES_ENVIRONMENT` |
| other            | stdout, or `--json`                                                            |

## Repo config

An optional `git-pages.yml` at the repository root configures serving (`spa`, `clean_urls`, `not_found`, `redirects`, `headers`) per deployment, so previews test changes. `name` and `domain` apply on production deploys only. Reference: [spec 5.2](../spec/05-configuration.md#52-repo-config-git-pagesyml).
