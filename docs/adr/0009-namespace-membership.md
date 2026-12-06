# Enabled namespaces have members: forge identities that proved they own it

An enabled namespace exists once per server and is shared. The forge identities that proved, on the forge, that they're an owner/admin of it are its **members**. The first identity's `namespace enable` creates the namespace. Any later `enable` by another owner means _join_. Membership is stored, belongs to the identity rather than the account, and grants no power over projects: ADR-0002 still decides that, live from the forge.

Members answer the question "who on this server can vouch for this namespace?". They provide the tokens for background checks (such as the daily GitLab path check), and they're shown in every namespace list.

## Considered Options

- **`enabled_by` as the only link** (before): rejected. Every repeat `enable` overwrote it, background checks used only that account's tokens, and removing that account silently broke path verification for private GitLab groups even though other owners were still on the server.
- **A single steward per namespace**: rejected. That is an owner by another name, which ADR-0002 rejected.
- **Membership derived live from the forge**: rejected in favor of an explicit, stored opt-in. A stored list goes stale, so every member is re-checked live and flagged when it no longer verifies, instead of disappearing silently.
- **Account-level membership**: rejected. An account with a personal and a work identity would blur which identity actually vouches. With identity-level membership, the "no longer owner" flag is exact.
- **Admin force-enable/force-join**: rejected. Once an org is enabled, any of its repo writers can deploy by adding CI config. So nobody, the operator included, opts in an org whose owners didn't.

## Consequences

- A personal namespace is the special case whose only possible member is its own identity. It's enabled when that identity is linked. When it loses that member (unlink, or account removal), it's **disabled**.
- An org/group that loses its last member, whether by `leave`, unlink, `member remove` or account removal, becomes **orphaned**. It stays enabled and keeps deploying, but every namespace list shows a "no members" warning, and background checks fall back to anonymous access. That suspends path matching for private GitLab groups until an owner joins. Anyone can orphan a namespace this way, deliberately: the warning is the safety net, not a `last_member` rule.
- `enabled_by` is audit only. It keeps the first enabler and is never overwritten.
- Members that no longer verify as owner/admin on the forge are flagged (`⚠ no longer owner`). Admins can remove them.
