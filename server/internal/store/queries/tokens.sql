-- name: CreateDeployToken :one
INSERT INTO deploy_tokens (token_hash, forge, forge_repo_id, repo_path, namespace_id, namespace_path, description, allow_production, created_by, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetDeployTokenByHash :one
SELECT * FROM deploy_tokens WHERE token_hash = ?;

-- name: GetDeployToken :one
SELECT * FROM deploy_tokens WHERE id = ?;

-- name: ListRepoDeployTokens :many
SELECT * FROM deploy_tokens WHERE forge = ? AND forge_repo_id = ? ORDER BY id;

-- name: TouchDeployToken :exec
UPDATE deploy_tokens SET last_used_at = ? WHERE id = ?;

-- name: DeleteDeployToken :exec
DELETE FROM deploy_tokens WHERE id = ?;

-- name: DeleteRepoDeployTokens :exec
DELETE FROM deploy_tokens WHERE forge = ? AND forge_repo_id = ?;

-- name: UpdateRepoDeployTokens :exec
UPDATE deploy_tokens SET repo_path = ?, namespace_path = ? WHERE forge = ? AND forge_repo_id = ? AND namespace_id = ?;
