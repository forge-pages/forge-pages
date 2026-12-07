# forge-pages

## 0.1.0-beta.0

### Minor Changes

- 6d1be57: Show accounts by name everywhere: invite lists (CLI and TUI) now show who
  created and who redeemed each invite. Admins can rename accounts with
  `git pages user rename <id> <name>` or `e` on the TUI Users tab.

  Accounts can link several users of the same forge and may do what any of
  them may do. `git pages link` links another identity without replacing your
  session, `git pages unlink <host>/<username>` removes one of your own, and the
  TUI has an Account tab for both.

  The TUI Namespaces tab can also disable a namespace and delete its projects
  (`D`), and namespace lists show who enabled each one.

- f05fd14: Introduce the forge-pages server and CLI, with GitHub, GitLab, and Forgejo
  deployments, pull request previews, custom domains, and backup and restore.
  GitHub releases and GHCR images are published under the `forge-pages`
  organization.
- affd774: Enabled namespaces now have members: the forge identities that proved they own
  or administer them. Running `git pages namespace enable` on a namespace that's
  already enabled joins it, `git pages namespace leave` ends your membership, and
  admins can remove members with `git pages namespace member remove`. Namespace
  lists (CLI and TUI) show the members and warn when a namespace has none or a
  member is no longer an owner on the forge. "Enabled by" now always shows the
  first account that enabled a namespace.

  Unlinking an identity or removing an account disables its personal namespaces.

  Projects follow repository transfers between deploys, and project lists warn
  when a project's repository is in a namespace that isn't enabled. Deploy tokens
  follow too, so they can't deploy a transferred repository into a namespace that
  isn't enabled.

  **Breaking:** the database schema changed without a migration. Start from a
  fresh data directory.

- 37509a1: The server and the CLI are now separate binaries. `forge-pages` (also `git pages`
  and `fp`) is only the CLI and no longer contains any server code. The server is
  `forge-pages-server`, released as its own archives and in the
  `ghcr.io/forge-pages/forge-pages` image.

  **Breaking:** `forge-pages server`, `forge-pages server backup` and
  `forge-pages healthcheck` are now `forge-pages-server`,
  `forge-pages-server backup` and `forge-pages-server healthcheck`. The server
  image's entrypoint is `forge-pages-server` with no default command. If you pass
  `server` as the container command, remove it. The `infrastructure/` compose
  stack is updated to match.
