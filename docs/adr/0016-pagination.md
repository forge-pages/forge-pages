# Page collections on the server

Accepted for the [API migration](../spec/13-api-contract.md).

Unbounded lists waste requests to forges, browser memory and terminal rendering work. Numbered pages support direct links and jumping between result sets. Use stable ordering and totals over authorized matches. Offset pagination can shift under concurrent changes. Refresh after mutations and recover from an empty last page.

## Consequences

Replace collection responses in `/api/v1` in a coordinated pre-1.0 minor release. Upgrade every consumer together. CLI commands traverse pages by default. Web and TUI request one page at a time. Discovery can use provider continuation when exact totals are unavailable. Keep small bounded configuration lists simple.
