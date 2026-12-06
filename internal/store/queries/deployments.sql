-- name: CreateDeployment :one
INSERT INTO deployments (project_id, environment, preview_number, status, commit_sha, ref, config, created_by, created_at)
VALUES (?, ?, ?, 'staging', ?, ?, ?, ?, ?) RETURNING *;

-- name: FinishDeployment :exec
UPDATE deployments SET status = 'active', file_count = ?, size_bytes = ? WHERE id = ?;

-- name: DeactivateOtherDeployments :exec
UPDATE deployments SET status = 'inactive' WHERE project_id = ? AND environment = ? AND id != ? AND status = 'active';

-- name: SetDeploymentStatus :exec
UPDATE deployments SET status = ? WHERE id = ?;

-- name: GetDeployment :one
SELECT * FROM deployments WHERE id = ?;

-- name: DeleteDeployment :exec
DELETE FROM deployments WHERE id = ?;

-- name: ListProjectDeployments :many
SELECT * FROM deployments WHERE project_id = ? AND status != 'staging' ORDER BY created_at DESC, id DESC;

-- name: ListEnvironmentDeployments :many
SELECT * FROM deployments WHERE project_id = ? AND environment = ? AND status != 'staging' ORDER BY created_at DESC, id DESC;

-- name: ListDeploymentIDs :many
SELECT id FROM deployments;

-- name: ListStaleStagingDeployments :many
SELECT * FROM deployments WHERE status = 'staging' AND created_at < ?;
