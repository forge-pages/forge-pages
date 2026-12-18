-- name: CreateProject :one
INSERT INTO projects (forge, forge_repo_id, repo_path, namespace_id, namespace_path, name, production_branch, created_at, updated_at, stable_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, lower(hex(randomblob(16)))) RETURNING *;

-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: GetProjectByRepo :one
SELECT * FROM projects WHERE forge = ? AND forge_repo_id = ?;

-- name: GetProjectByName :one
SELECT * FROM projects WHERE name = ?;

-- name: GetProjectByPath :one
SELECT * FROM projects WHERE forge = ? AND lower(repo_path) = lower(sqlc.arg(path));

-- name: ListProjects :many
SELECT * FROM projects ORDER BY name;

-- name: ListForgeProjects :many
SELECT * FROM projects WHERE forge = ? ORDER BY name;

-- name: UpdateProjectRepo :exec
UPDATE projects SET repo_path = ?, namespace_id = ?, namespace_path = ?, updated_at = ? WHERE id = ?;

-- name: SetProjectName :exec
-- The new name hasn't passed the DNS conflict check. CommitRename keeps the result of a reservation.
UPDATE projects SET name = ?, names_checked = 0, updated_at = ? WHERE id = ?;

-- name: SetProductionBranch :exec
UPDATE projects SET production_branch = ?, updated_at = ? WHERE id = ?;

-- name: SetProjectActiveDeployment :exec
UPDATE projects SET active_deployment_id = ?, updated_at = ? WHERE id = ?;

-- name: DeleteProject :exec
DELETE FROM projects WHERE id = ?;

-- name: GetPreview :one
SELECT * FROM previews WHERE project_id = ? AND number = ?;

-- name: ListPreviews :many
SELECT * FROM previews WHERE project_id = ? ORDER BY number;

-- name: UpsertPreview :one
INSERT INTO previews (project_id, number, active_deployment_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (project_id, number) DO UPDATE SET active_deployment_id = excluded.active_deployment_id, updated_at = excluded.updated_at
RETURNING *;

-- name: DeletePreview :exec
DELETE FROM previews WHERE id = ?;

-- name: ListStalePreviews :many
SELECT * FROM previews WHERE updated_at < ?;

-- name: ResolveProductionByName :one
SELECT p.id AS project_id, p.name, d.id AS deployment_id, d.config
FROM projects p JOIN deployments d ON d.id = p.active_deployment_id
WHERE p.name = ?;

-- name: ResolvePreviewByName :one
SELECT p.id AS project_id, p.name, d.id AS deployment_id, d.config
FROM projects p
JOIN previews v ON v.project_id = p.id
JOIN deployments d ON d.id = v.active_deployment_id
WHERE p.name = ? AND v.number = ?;

-- name: ResolveProductionByDomain :one
-- Whether the domain's certificate is ready, and which domain is primary, is up to the caller.
SELECT p.id AS project_id, p.name, d.id AS deployment_id, d.config
FROM domains m
JOIN projects p ON p.id = m.project_id
JOIN deployments d ON d.id = p.active_deployment_id
WHERE m.domain = ? AND m.verified = 1;

-- name: ProjectNameExists :one
SELECT COUNT(*) FROM projects WHERE name = ?;

-- name: PreviewExists :one
SELECT COUNT(*) FROM previews v JOIN projects p ON p.id = v.project_id WHERE p.name = ? AND v.number = ?;

-- name: CountPreviewsByProject :many
SELECT project_id, COUNT(*) AS previews FROM previews GROUP BY project_id;
