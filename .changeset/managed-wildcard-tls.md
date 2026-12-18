---
"forge-pages": minor
---

Forge Pages now terminates HTTPS and manages Let's Encrypt certificates directly. The first preview for a project provisions a wildcard certificate that later previews reuse. Deploys report progress while waiting for coverage. Administrators can inspect certificates and retry failed provisioning with `git pages tls`.

Production upgrades require a maintenance window, Porkbun DNS credentials and a new setup step. Follow the [managed TLS upgrade guide](docs/guides/operator.md#first-upgrade-to-managed-tls) before updating. Local development with a `.localhost` base needs no DNS credentials.
