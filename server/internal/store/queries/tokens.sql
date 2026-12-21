-- name: CreateDeployToken :one
INSERT INTO deploy_tokens (token_hash, forge, forge_repo_id, repo_path, namespace_id, namespace_path, description, scopes, preview_number, created_by, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetDeployTokenByHash :one
SELECT * FROM deploy_tokens WHERE token_hash = ?;

-- name: GetDeployToken :one
SELECT * FROM deploy_tokens WHERE id = ?;

-- name: ListRepoDeployTokens :many
SELECT * FROM deploy_tokens WHERE forge = ? AND forge_repo_id = ? ORDER BY id;

-- name: TouchDeployToken :exec
-- Recorded at most once per interval: before is now minus the interval.
UPDATE deploy_tokens SET last_used_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE id = sqlc.arg(id) AND (last_used_at IS NULL OR last_used_at < CAST(sqlc.arg(before) AS INTEGER));

-- name: DeleteDeployToken :exec
DELETE FROM deploy_tokens WHERE id = ?;

-- name: DeleteRepoDeployTokens :exec
DELETE FROM deploy_tokens WHERE forge = ? AND forge_repo_id = ?;

-- name: UpdateRepoDeployTokens :exec
UPDATE deploy_tokens SET repo_path = ?, namespace_path = ? WHERE forge = ? AND forge_repo_id = ? AND namespace_id = ?;

-- name: DeletePreviewProjectTokens :execrows
-- Tokens bound to a pull/merge request end with its preview.
DELETE FROM deploy_tokens WHERE forge = ? AND forge_repo_id = ? AND preview_number = ?;

-- name: DeleteOrphanPreviewTokens :execrows
-- PR-bound tokens whose PR never deployed and has no pending policy expire like a pending policy.
DELETE FROM deploy_tokens
WHERE deploy_tokens.preview_number IS NOT NULL AND deploy_tokens.created_at < sqlc.arg(before)
    AND NOT EXISTS (
        SELECT 1 FROM projects p JOIN previews v ON v.project_id = p.id
        WHERE p.forge = deploy_tokens.forge AND p.forge_repo_id = deploy_tokens.forge_repo_id AND v.number = deploy_tokens.preview_number)
    AND NOT EXISTS (
        SELECT 1 FROM projects p JOIN access_policies a ON a.project_id = p.id
        WHERE p.forge = deploy_tokens.forge AND p.forge_repo_id = deploy_tokens.forge_repo_id
            AND a.target = 'preview' AND a.preview_number = deploy_tokens.preview_number);
