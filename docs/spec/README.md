# forge-pages specification

These specifications describe the agreed target architecture. The repository’s `WEB_PLAN.md` tracks the management release. The released 0.5.0 browser UI covers viewer authentication. For deployed behavior use the guides matching your release. See the [glossary](../../GLOSSARY.md) and [management decision](../adr/0013-management-dashboard.md).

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
| 11  | [Protection](11-protection.md)                           | Access policies, viewer authentication, project tokens and enforcement     |
| 12  | [Web management](12-web-management.md)                   | Browser workflows, TUI parity, frontend architecture and verification      |
| 13  | [API contract](13-api-contract.md)                       | OpenAPI, generated clients, pagination, discovery and migration            |
