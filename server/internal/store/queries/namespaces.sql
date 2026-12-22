-- name: UpsertNamespace :one
INSERT INTO namespaces (forge, forge_namespace_id, path, kind, enabled_by, enabled_at, checked_at)
VALUES (?, ?, ?, ?, ?, sqlc.arg(enabled_at), sqlc.arg(enabled_at))
ON CONFLICT (forge, forge_namespace_id) DO UPDATE
SET path = excluded.path, checked_at = excluded.checked_at
RETURNING *;

-- name: GetNamespace :one
SELECT * FROM namespaces WHERE forge = ? AND forge_namespace_id = ?;

-- name: GetNamespaceByPath :one
SELECT * FROM namespaces WHERE forge = ? AND lower(path) = lower(sqlc.arg(path));

-- name: ListNamespaces :many
SELECT * FROM namespaces ORDER BY forge, path;

-- name: ListForgeNamespaces :many
SELECT * FROM namespaces WHERE forge = ? ORDER BY path;

-- name: SetNamespaceChecked :exec
UPDATE namespaces SET checked_at = ? WHERE id = ? AND path = ?;

-- name: DeleteNamespace :exec
DELETE FROM namespaces WHERE id = ?;

-- name: AddNamespaceMember :execrows
INSERT INTO namespace_members (namespace_id, identity_id, joined_at) VALUES (?, ?, ?)
ON CONFLICT (namespace_id, identity_id) DO NOTHING;

-- name: DeleteNamespaceMember :execrows
DELETE FROM namespace_members WHERE namespace_id = ? AND identity_id = ?;

-- name: DeleteAccountNamespaceMembers :execrows
DELETE FROM namespace_members
WHERE namespace_id = ? AND identity_id IN (SELECT id FROM forge_identities WHERE account_id = ?);

-- name: ListNamespaceMemberIdentities :many
SELECT i.* FROM forge_identities i
JOIN namespace_members m ON m.identity_id = i.id
WHERE m.namespace_id = ? ORDER BY m.joined_at, i.id;

-- name: ListNamespaceMembers :many
SELECT m.namespace_id, m.joined_at, i.id AS identity_id, i.forge, i.username, i.account_id, a.name AS account_name
FROM namespace_members m
JOIN forge_identities i ON i.id = m.identity_id
JOIN accounts a ON a.id = i.account_id
ORDER BY m.namespace_id, m.joined_at, i.id;

-- name: ListNamespaceMembersOf :many
SELECT m.namespace_id, m.joined_at, i.id AS identity_id, i.forge, i.username, i.account_id, a.name AS account_name
FROM namespace_members m
JOIN forge_identities i ON i.id = m.identity_id
JOIN accounts a ON a.id = i.account_id
WHERE m.namespace_id = ?
ORDER BY m.joined_at, i.id;

-- name: ListPersonalNamespaces :many
SELECT n.*, i.account_id FROM namespaces n
JOIN namespace_members m ON m.namespace_id = n.id
JOIN forge_identities i ON i.id = m.identity_id
WHERE n.kind = 'user' ORDER BY n.forge, n.path;

-- name: DeleteMemberlessPersonalNamespaces :execrows
DELETE FROM namespaces
WHERE kind = 'user' AND NOT EXISTS (SELECT 1 FROM namespace_members m WHERE m.namespace_id = namespaces.id);

-- name: CountNamespacesPage :one
SELECT COUNT(*) FROM namespaces n
WHERE CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(n.forge || '/' || n.path || ' ' || n.kind), CAST(sqlc.arg(search) AS TEXT)) > 0;

-- name: ListNamespacesPage :many
SELECT n.*, (SELECT COUNT(*) FROM namespace_members m WHERE m.namespace_id = n.id) AS member_count
FROM namespaces n
CROSS JOIN (SELECT CAST(sqlc.arg(sort) AS TEXT) AS sort_by, CAST(sqlc.arg(descending) AS INTEGER) AS descending) o
WHERE CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(n.forge || '/' || n.path || ' ' || n.kind), CAST(sqlc.arg(search) AS TEXT)) > 0
ORDER BY
    CASE WHEN o.descending = 0 AND o.sort_by = 'namespace' THEN n.forge || '/' || n.path END ASC,
    CASE WHEN o.descending = 1 AND o.sort_by = 'namespace' THEN n.forge || '/' || n.path END DESC,
    CASE WHEN o.descending = 0 AND o.sort_by = 'enabled_at' THEN n.enabled_at END ASC,
    CASE WHEN o.descending = 1 AND o.sort_by = 'enabled_at' THEN n.enabled_at END DESC,
    CASE WHEN o.descending = 0 THEN n.id END ASC,
    CASE WHEN o.descending = 1 THEN n.id END DESC
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);
