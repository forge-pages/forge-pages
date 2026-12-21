---
"forge-pages": minor
---

Manage projects, accounts, protected environments and namespaces in the embedded dashboard. Registration is also available in the TUI. Browser sign-in uses the configured forge callback and the same session lifetime as the CLI. Set `web.enabled` to false to retain CLI-only management.

**Breaking API change.** Upgrade the server, CLI and automation together. Collection endpoints under `/api/v1` now return pages. Read `items`, then request the next `page` until the reported total is reached. See the [API migration](docs/spec/13-api-contract.md) and [operator guide](docs/guides/operator.md).
