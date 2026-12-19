# Permissions are derived live from the forge; forge-pages has no project ACLs

Projects have no owner inside forge-pages. The forge determines each account’s management permissions through its linked identities. CI identity tokens establish deployment authority for their repository and ref. Project tokens delegate specific operations under the [token scope decision](0012-project-token-scopes.md).

## Considered Options

- **Projects owned by the account that enabled the namespace, with explicit sharing**: rejected. It needs an ACL model and has unclear semantics when two accounts enable the same org.
- **Pages-side teams mirroring the forge**: rejected because it duplicates the forge and drifts.

## Consequences

- Every human management call costs a forge API request (cached ~60 s), and needs the user's stored forge OAuth token.
- An enabled namespace belongs to the server, not to the account that enabled it, and survives that account's removal.
- Enabling an org requires being an owner/admin of it on the forge, so a single member can't opt in a whole org.

## Extension for private viewing

[Environment access](0011-environment-access.md) uses the same repository permission resolution. Record ordinary permission and explicit read evidence independently. A public repository can be readable by the entire forge while its preview is limited to collaborators. Raising the threshold to write would exclude legitimate read-only collaborators. A separate membership database would duplicate forge state.

Use the selected viewer identity alone for site access. Keep the highest linked permission rule for management. A viewer login never grants an account or project administration.
