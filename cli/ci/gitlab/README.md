# forge-pages GitLab CI/CD component

Deploys a static site built in GitLab CI to a [forge-pages](https://github.com/forge-pages/forge-pages) server, using the job's CI identity token (`id_tokens:`). The default branch deploys production; merge request pipelines deploy a `pr-<iid>` preview, shown in the MR widget. GitLab stops the environment when the MR is merged or closed, which deletes the preview.

Publish this directory to a GitLab component repository you control, and replace the example path with that repository.

```yaml
include:
  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.5.0
    inputs:
      server: https://pages.example.com
      dir: public
      build_job: build

build:
  stage: build
  image: node:22
  script: [npm ci, npm run build]
  artifacts: { paths: [public] }
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
```

| Input        | Default                                 | Description                                              |
| ------------ | --------------------------------------- | -------------------------------------------------------- |
| `server`     | — (required)                            | forge-pages server URL (also the token audience)         |
| `dir`        | `public`                                | Directory with the built site                            |
| `build_job`  | `build`                                 | Job providing `dir` as an artifact (optional need)       |
| `stage`      | `deploy`                                | Stage of the generated jobs                              |
| `image`      | `ghcr.io/forge-pages/forge-pages-cli:0` | CI image (needs a shell)                                 |
| `job_prefix` | `pages`                                 | Generated jobs are `<prefix>:deploy` and `<prefix>:stop` |

**Preview comment (optional):** add a masked CI/CD variable `FORGE_PAGES_GITLAB_TOKEN` with a project access token (`api` scope, Reporter or higher). Without it, a warning is printed and the MR widget still links the preview.

The deploy job writes `forge-pages.env` (`FORGE_PAGES_URL`, `FORGE_PAGES_PROJECT`, `FORGE_PAGES_ENVIRONMENT`, `FORGE_PAGES_ACCESS`) as a dotenv report for later jobs. `FORGE_PAGES_ACCESS` is `public`, `private` or `password`.

Self-managed GitLab: mirror this project to your instance, or use the CLI directly (see the forge-pages CI guide).
