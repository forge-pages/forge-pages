# forge-pages specification

These specifications describe the agreed target architecture. The current release still uses Caddy in production. Follow the [implementation plan](../../WILDCARD_PLAN.md) for the transition. See the [glossary](../../GLOSSARY.md) and [ADRs](../adr/).

| #   | Document                                                 | Covers                                                                     |
| --- | -------------------------------------------------------- | -------------------------------------------------------------------------- |
| 1   | [Overview](01-overview.md)                               | Goals, non-goals, architecture, components                                 |
| 2   | [Accounts & permissions](02-accounts-and-permissions.md) | Bootstrap, invites, login, namespaces, forge-derived permissions           |
| 3   | [Deployments](03-deployments.md)                         | Deploy flow, CI identity tokens, production vs preview, retention, cleanup |
| 4   | [Routing, domains & serving](04-routing-and-serving.md)  | Hostnames, project names, custom domains, managed HTTPS, serving rules     |
| 5   | [Configuration](05-configuration.md)                     | Server config, repo config (`forge-pages.yml`)                             |
| 6   | [CLI & API](06-cli-and-api.md)                           | Commands for CI and humans, HTTP API                                       |
| 7   | [CI integrations](07-ci-integrations.md)                 | GitHub Actions, GitLab CI, Forgejo Actions, generic CI, preview comments   |
| 8   | [Security](08-security.md)                               | Threat model and mitigations                                               |
| 9   | [Roadmap & open questions](09-roadmap.md)                | v1 scope, later work, unresolved items                                     |
| 10  | [Managed TLS and DNS](10-managed-tls.md)                 | Certificate inventory, DNS authority, reconciliation, recovery             |
