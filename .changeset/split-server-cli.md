---
"forge-pages": minor
---

The server and the CLI are now separate binaries. `forge-pages` (also `git pages`
and `fp`) is only the CLI and no longer contains any server code. The server is
`forge-pages-server`, released as its own archives and in the
`ghcr.io/forge-pages/forge-pages` image.

**Breaking:** `forge-pages server`, `forge-pages server backup` and
`forge-pages healthcheck` are now `forge-pages-server`,
`forge-pages-server backup` and `forge-pages-server healthcheck`. The server
image's entrypoint is `forge-pages-server` with no default command. If you pass
`server` as the container command, remove it. The `infrastructure/` compose
stack is updated to match.
