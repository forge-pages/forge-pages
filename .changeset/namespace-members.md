---
"forge-pages": minor
---

Enabled namespaces now have members: the forge identities that proved they own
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
