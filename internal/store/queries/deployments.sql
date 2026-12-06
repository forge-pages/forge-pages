-- name: ReserveDeploymentID :one
UPDATE deployment_sequence SET last_id = last_id + 1 RETURNING last_id;

-- name: CreateDeployment :one
INSERT INTO deployments (id, project_id, environment, preview_number, status, commit_sha, ref, config, file_count, size_bytes, created_by, created_at)
VALUES (?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?, ?) RETURNING *;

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

-- name: ListPublishedDeploymentIDs :many
SELECT id FROM deployments WHERE status != 'staging' ORDER BY id;

-- name: ListDeploymentIDs :many
SELECT id FROM deployments;

-- name: DeleteStaleStagingDeployments :exec
DELETE FROM deployments WHERE status = 'staging' AND created_at < ?;
