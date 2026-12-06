-- name: UpsertNamespace :one
INSERT INTO namespaces (forge, forge_namespace_id, path, kind, enabled_by, enabled_at, checked_at)
VALUES (?, ?, ?, ?, ?, sqlc.arg(enabled_at), sqlc.arg(enabled_at))
ON CONFLICT (forge, forge_namespace_id) DO UPDATE
SET path = excluded.path, enabled_by = COALESCE(excluded.enabled_by, namespaces.enabled_by), checked_at = excluded.checked_at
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
