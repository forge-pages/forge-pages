---
"forge-pages": minor
---

The CLI now downloads from public GitHub releases. Install it with
`curl -fsSL https://github.com/forge-pages/forge-pages/releases/latest/download/install.sh | sh`.
The container images can be pulled without a registry login.

**Breaking:** the deploy action's `download-token` input and `install.sh`'s
`--github-cli` flag are removed. Drop `download-token` from your workflows.
