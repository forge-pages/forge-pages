# Permissions are derived live from the forge; forge-pages has no project ACLs

forge-pages accounts only decide which namespaces (forge users and orgs/groups) may use the server. Everything per project is checked live against the forge: who may deploy (by CI identity token from that repo) and who may manage (by the caller's repo permission via their OAuth token). Projects have no owner inside forge-pages. This answers "how do pages users share projects?" without building anything: sharing is whatever the forge says, and it can never drift out of sync.

## Considered Options

- **Projects owned by the account that enabled the namespace, with explicit sharing**: rejected. It needs an ACL model and has unclear semantics when two accounts enable the same org.
- **Pages-side teams mirroring the forge**: rejected because it duplicates the forge and drifts.

## Consequences

- Every human management call costs a forge API request (cached ~60 s), and needs the user's stored forge OAuth token.
- An enabled namespace belongs to the server, not to the account that enabled it, and survives that account's removal.
- Enabling an org requires being an owner/admin of it on the forge, so a single member can't opt in a whole org.
