---
"forge-pages": patch
---

The docker-compose and action mirrors are now tagged `vX.Y.Z`, like the main
repository. The GitLab component keeps plain `X.Y.Z`, which its CI/CD catalog
requires. `fp-infra update 1.2.3` still works and resolves to `v1.2.3`.
