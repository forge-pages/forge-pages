-- name: RequireActivePreviewWildcards :execrows
UPDATE projects SET preview_wildcard = 1
WHERE preview_wildcard = 0 AND EXISTS (
    SELECT 1 FROM previews v
    WHERE v.project_id = projects.id AND v.active_deployment_id IS NOT NULL AND v.updated_at >= sqlc.arg(active_since)
);

-- name: RequirePreviewWildcard :one
UPDATE projects SET preview_wildcard = 1 WHERE stable_id = ? RETURNING *;

-- name: MarkProjectNamesChecked :execrows
UPDATE projects SET names_checked = 1 WHERE stable_id = ? AND name = ?;

-- name: GetProjectByStableID :one
SELECT * FROM projects WHERE stable_id = ?;

-- name: GetDomainByChallenge :one
SELECT * FROM domains WHERE challenge = ?;

-- name: ListDesiredCertificates :many
-- Every certificate the database asks for. The base domain, its wildcard and the API host come from
-- the config. name is a project label whose preview wildcard is required (preview, candidate) or a
-- custom domain (domain). project is the name of the project the certificate is for.
SELECT 'preview' AS kind, p.name, p.stable_id AS owner, p.id AS project_id, p.names_checked, p.name AS project
FROM projects p WHERE p.preview_wildcard = 1
UNION ALL
SELECT 'candidate' AS kind, r.name, r.token AS owner, r.project_id, r.names_checked, p.name AS project
FROM name_reservations r JOIN projects p ON p.id = r.project_id WHERE p.preview_wildcard = 1
UNION ALL
SELECT 'domain' AS kind, d.domain AS name, d.challenge AS owner, d.project_id, 1 AS names_checked, p.name AS project
FROM domains d JOIN projects p ON p.id = d.project_id WHERE d.verified = 1
ORDER BY kind, name;

-- name: ListPrimaryCandidates :many
-- The verified claims that can be a project's primary domain, in order of preference: the
-- configured one, then the one retained while it isn't ready.
SELECT * FROM domains WHERE project_id = ? AND verified = 1 AND (position = 0 OR retained_primary = 1) ORDER BY position;

-- name: RetainPrimary :exec
UPDATE domains SET retained_primary = CASE WHEN challenge = sqlc.arg(challenge) THEN 1 ELSE 0 END WHERE project_id = sqlc.arg(project_id);

-- name: FinishPrimaryTransition :exec
-- Forgets the retained primary once the configured one is ready. challenge is the claim that became
-- ready: a claim that is no longer the configured primary changes nothing.
UPDATE domains SET retained_primary = 0
WHERE retained_primary = 1 AND project_id = (
    SELECT c.project_id FROM domains c WHERE c.challenge = ? AND c.position = 0 AND c.verified = 1
);

-- name: CreateReservation :one
INSERT INTO name_reservations (name, project_id, token, created_at)
VALUES (?, ?, lower(hex(randomblob(16))), ?) RETURNING *;

-- name: TakeOverReservation :one
UPDATE name_reservations SET token = lower(hex(randomblob(16))) WHERE project_id = ? AND name = ? RETURNING *;

-- name: GetReservation :one
SELECT * FROM name_reservations WHERE token = ?;

-- name: GetReservationByName :one
SELECT * FROM name_reservations WHERE name = ?;

-- name: GetReservationByProject :one
SELECT * FROM name_reservations WHERE project_id = ?;

-- name: ListReservations :many
SELECT * FROM name_reservations ORDER BY name;

-- name: MarkReservationChecked :execrows
UPDATE name_reservations SET names_checked = 1 WHERE token = ?;

-- name: MarkReservationResources :execrows
-- Adds to the resources an attempt created. Commit it before creating them, so a crash leaks none.
UPDATE name_reservations SET
    project_record = project_record | CAST(sqlc.arg(project_record) AS INTEGER),
    wildcard_record = wildcard_record | CAST(sqlc.arg(wildcard_record) AS INTEGER),
    certificate = certificate | CAST(sqlc.arg(certificate) AS INTEGER)
WHERE token = sqlc.arg(token);

-- name: DeleteReservation :execrows
DELETE FROM name_reservations WHERE token = ?;

-- name: BindReservedName :one
UPDATE projects SET name = sqlc.arg(name), names_checked = sqlc.arg(names_checked), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: QueueProjectCleanup :exec
-- A project that never passed the DNS conflict check may be shadowed by the operator's records, so
-- only its certificate is cleaned up.
INSERT INTO tls_cleanups (kind, name, owner, project_record, wildcard_record, certificate, next_attempt_at, created_at)
SELECT 'project', p.name, p.stable_id, p.names_checked, p.names_checked, 1, sqlc.arg(now), sqlc.arg(now)
FROM projects p WHERE p.id = sqlc.arg(project_id);

-- name: QueueReservationCleanup :exec
INSERT INTO tls_cleanups (kind, name, owner, project_record, wildcard_record, certificate, next_attempt_at, created_at)
SELECT 'project', r.name, r.token, r.project_record, r.wildcard_record, r.certificate, sqlc.arg(now), sqlc.arg(now)
FROM name_reservations r
WHERE r.token = sqlc.arg(token) AND (r.project_record = 1 OR r.wildcard_record = 1 OR r.certificate = 1);

-- name: QueueDomainCleanup :exec
-- The server never changes a custom domain's DNS. Unverified claims never had a certificate.
INSERT INTO tls_cleanups (kind, name, owner, project_record, wildcard_record, certificate, next_attempt_at, created_at)
SELECT 'domain', d.domain, d.challenge, 0, 0, 1, sqlc.arg(now), sqlc.arg(now)
FROM domains d WHERE d.challenge = sqlc.arg(challenge) AND d.verified = 1;

-- name: ListCleanups :many
SELECT * FROM tls_cleanups ORDER BY next_attempt_at, id;

-- name: ListDueCleanups :many
SELECT * FROM tls_cleanups WHERE next_attempt_at <= sqlc.arg(now) ORDER BY next_attempt_at, id;

-- name: RetryCleanup :exec
UPDATE tls_cleanups SET attempts = attempts + 1, last_error = ?, next_attempt_at = ? WHERE id = ?;

-- name: CompleteCleanup :exec
DELETE FROM tls_cleanups WHERE id = ?;
