-- name: UpsertNamespace :one
INSERT INTO namespaces (forge, forge_namespace_id, path, kind, enabled_by, enabled_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (forge, forge_namespace_id) DO UPDATE SET path = excluded.path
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
UPDATE namespaces SET path = ?, checked_at = ? WHERE id = ?;

-- name: DeleteNamespace :exec
DELETE FROM namespaces WHERE id = ?;
