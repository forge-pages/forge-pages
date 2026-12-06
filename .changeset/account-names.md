---
"forge-pages": minor
---

Show accounts by name everywhere: invite lists (CLI and TUI) now show who
created and who redeemed each invite. Admins can rename accounts with
`git pages user rename <id> <name>` or `e` on the TUI Users tab.

Accounts can link several users of the same forge and may do what any of
them may do. `git pages link` links another identity without replacing your
session, `git pages unlink <host>/<username>` removes one of your own, and the
TUI has an Account tab for both.

The TUI Namespaces tab can also disable a namespace and delete its projects
(`D`), and namespace lists show who enabled each one.
