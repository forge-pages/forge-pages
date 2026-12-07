-- name: GetProjectDomain :one
SELECT * FROM domains WHERE project_id = ?;

-- name: GetVerifiedDomain :one
SELECT * FROM domains WHERE domain = ? AND verified = 1;

-- name: ClaimDomain :one
INSERT INTO domains (project_id, domain, created_at, challenge) VALUES (?, ?, ?, ?)
ON CONFLICT (project_id) DO UPDATE SET domain = excluded.domain, verified = 0, verified_at = NULL,
    last_checked_at = NULL, failing_since = NULL, last_error = '', created_at = excluded.created_at,
    challenge = excluded.challenge, legacy_proof = 0
RETURNING *;

-- name: DeleteProjectDomain :exec
DELETE FROM domains WHERE project_id = ?;

-- name: DeleteDomain :exec
DELETE FROM domains WHERE challenge = ? AND failing_since <= ?;

-- name: ListDomains :many
SELECT * FROM domains ORDER BY id;

-- name: MarkDomainOK :one
UPDATE domains SET verified = 1, verified_at = COALESCE(verified_at, ?), last_checked_at = ?, failing_since = NULL, last_error = ''
WHERE challenge = ? RETURNING *;

-- name: MarkDomainFailing :one
UPDATE domains SET last_checked_at = ?, failing_since = COALESCE(failing_since, ?), last_error = ?
WHERE challenge = ? RETURNING *;
