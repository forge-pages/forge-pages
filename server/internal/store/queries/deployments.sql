-- name: ReserveDeploymentID :one
UPDATE deployment_sequence SET last_id = last_id + 1 RETURNING last_id;

-- Deployments are written already published ('active'), then become 'inactive' when replaced.
-- The schema's CHECK constraint still allows an unused 'staging' status that is never written:
-- rebuilding the table in SQLite would need foreign keys off, which migrations can't do in their
-- transaction, so the constraint stays.

-- name: CreateDeployment :one
INSERT INTO deployments (id, project_id, environment, preview_number, status, commit_sha, ref, config, file_count, size_bytes, created_by, created_at, ci)
VALUES (?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: DeactivateOtherDeployments :exec
UPDATE deployments SET status = 'inactive' WHERE project_id = ? AND environment = ? AND id != ? AND status = 'active';

-- name: SetDeploymentStatus :exec
UPDATE deployments SET status = ? WHERE id = ?;

-- name: GetDeployment :one
SELECT * FROM deployments WHERE id = ?;

-- name: DeleteDeployment :exec
DELETE FROM deployments WHERE id = ?;

-- name: ListProjectDeployments :many
SELECT * FROM deployments WHERE project_id = ? ORDER BY created_at DESC, id DESC;

-- name: ListEnvironmentDeployments :many
SELECT * FROM deployments WHERE project_id = ? AND environment = ? ORDER BY created_at DESC, id DESC;

-- name: ListDeploymentIDs :many
SELECT id FROM deployments ORDER BY id;
