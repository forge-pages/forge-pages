# CI builds, the server only stores and serves

The server never clones repositories or runs build commands. The forge's own CI builds the site and uploads a tarball with `git pages deploy`. Running untrusted builds would require sandboxing, build images, runners and webhooks per forge, which is most of the complexity of a CI system. Every supported forge already has CI. This keeps the server a small, forge-agnostic static file host, and keeps the security boundary at "untrusted files" instead of "untrusted code".

## Considered Options

- **Server builds from git on webhook** (classic GitHub/GitLab Pages): rejected because of sandboxing and per-forge webhook work.
- **Server serves a `pages` branch**: rejected because previews would need per-PR branches pushed by CI anyway.
