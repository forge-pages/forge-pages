# Production rules are enforced server-side; the repo config can't widen them

Which branch may deploy production is stored per project on the server (default `main`, changed by a repo admin via the CLI) and checked against the CI identity token's `ref` claim. The repo config is part of the code under review, so a pull request could edit it. If it controlled the production branch, project name or custom domain, any PR could promote itself to production or hijack a domain. So `name` and `domains` from `forge-pages.yml` are applied only on production deploys, and nothing in it can change who may deploy where.

## Considered Options

- **Use the forge's default branch**: needs a forge API call (and credentials for private repos) on every production deploy.
- **Allow any protected ref**: only GitLab exposes `ref_protected` in its token, so it isn't portable.
