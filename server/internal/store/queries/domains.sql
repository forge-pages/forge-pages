-- name: ListProjectDomains :many
SELECT * FROM domains WHERE project_id = ? ORDER BY position, id;

-- name: GetPrimaryDomain :one
SELECT * FROM domains WHERE project_id = ? AND position = 0 AND verified = 1;

-- name: GetVerifiedDomain :one
SELECT * FROM domains WHERE domain = ? AND verified = 1;

-- name: ClaimDomain :one
INSERT INTO domains (project_id, domain, position, created_at, challenge) VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: SetDomainPosition :exec
UPDATE domains SET position = ? WHERE id = ?;

-- name: ReleaseDomain :exec
DELETE FROM domains WHERE id = ?;

-- name: DeleteDomain :exec
DELETE FROM domains WHERE challenge = ? AND failing_since <= ?;

-- name: ListDomains :many
SELECT * FROM domains ORDER BY project_id, position, id;

-- name: MarkDomainOK :one
UPDATE domains SET verified = 1, verified_at = COALESCE(verified_at, ?), last_checked_at = ?, failing_since = NULL, last_error = '',
    needs_txt = 0, needs_routing = 0
WHERE challenge = ? RETURNING *;

-- name: MarkDomainFailing :one
UPDATE domains SET last_checked_at = ?, failing_since = COALESCE(failing_since, ?), last_error = ?,
    needs_txt = ?, needs_routing = ?
WHERE challenge = ? RETURNING *;
