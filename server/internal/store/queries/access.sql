-- name: GetAccessPolicy :one
SELECT * FROM access_policies WHERE project_id = ? AND target = ? AND preview_number = ?;

-- name: ListProjectAccessPolicies :many
SELECT * FROM access_policies WHERE project_id = ? ORDER BY target, preview_number;

-- name: ListEnvironmentAccessPolicies :many
-- The rows that decide an environment's access: production's, or the preview default and the PR's.
SELECT * FROM access_policies
WHERE project_id = sqlc.arg(project_id)
    AND ((sqlc.arg(preview_number) = 0 AND target = 'production')
        OR (sqlc.arg(preview_number) > 0 AND (target = 'previews' OR (target = 'preview' AND preview_number = sqlc.arg(preview_number)))));

-- name: UpsertAccessPolicy :one
INSERT INTO access_policies (project_id, target, preview_number, mode, password_hash, revision, pending_until, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (project_id, target, preview_number) DO UPDATE SET
    mode = excluded.mode, password_hash = excluded.password_hash, revision = excluded.revision,
    pending_until = excluded.pending_until, updated_at = excluded.updated_at
RETURNING *;

-- name: DeleteAccessPolicy :one
DELETE FROM access_policies WHERE project_id = ? AND target = ? AND preview_number = ? RETURNING *;

-- name: ClearPendingAccessPolicy :exec
-- The PR's first deployment starts normal preview retention.
UPDATE access_policies SET pending_until = NULL WHERE project_id = ? AND target = 'preview' AND preview_number = ?;

-- name: ListExpiredPendingAccessPolicies :many
SELECT * FROM access_policies WHERE pending_until IS NOT NULL AND pending_until <= ?;
