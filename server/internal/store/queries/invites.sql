-- name: CreateInvite :one
INSERT INTO invites (code_hash, role, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?) RETURNING *;

-- name: GetInviteByHash :one
SELECT * FROM invites WHERE code_hash = ?;

-- name: RedeemInvite :execrows
UPDATE invites SET redeemed_at = ?, redeemed_by = ? WHERE id = ? AND redeemed_at IS NULL AND expires_at > ?;

-- name: DeleteInvite :execrows
DELETE FROM invites WHERE id = ?;

-- name: DeleteStaleInvites :execrows
DELETE FROM invites WHERE expires_at < ?;

-- name: CountInvitesPage :one
SELECT COUNT(*) FROM invites i
LEFT JOIN accounts c ON c.id = i.created_by
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR CAST(sqlc.arg(status) AS TEXT) =
    CASE WHEN i.redeemed_at IS NOT NULL THEN 'redeemed' WHEN i.expires_at <= sqlc.arg(now) THEN 'expired' ELSE 'open' END)
AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(
    CASE WHEN i.redeemed_at IS NOT NULL THEN 'redeemed' WHEN i.expires_at <= sqlc.arg(now) THEN 'expired' ELSE 'open' END
    || ' ' || i.role || ' ' || i.id || ' ' || coalesce(c.name, '')), CAST(sqlc.arg(search) AS TEXT)) > 0);

-- name: ListInvitesPage :many
SELECT i.* FROM invites i
CROSS JOIN (SELECT CAST(sqlc.arg(sort) AS TEXT) AS sort_by, CAST(sqlc.arg(descending) AS INTEGER) AS descending) o
LEFT JOIN accounts c ON c.id = i.created_by
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR CAST(sqlc.arg(status) AS TEXT) =
    CASE WHEN i.redeemed_at IS NOT NULL THEN 'redeemed' WHEN i.expires_at <= sqlc.arg(now) THEN 'expired' ELSE 'open' END)
AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(
    CASE WHEN i.redeemed_at IS NOT NULL THEN 'redeemed' WHEN i.expires_at <= sqlc.arg(now) THEN 'expired' ELSE 'open' END
    || ' ' || i.role || ' ' || i.id || ' ' || coalesce(c.name, '')), CAST(sqlc.arg(search) AS TEXT)) > 0)
ORDER BY
    CASE WHEN o.descending = 0 THEN CASE o.sort_by WHEN 'expires_at' THEN i.expires_at WHEN 'id' THEN i.id ELSE i.created_at END END ASC,
    CASE WHEN o.descending = 1 THEN CASE o.sort_by WHEN 'expires_at' THEN i.expires_at WHEN 'id' THEN i.id ELSE i.created_at END END DESC,
    CASE WHEN o.descending = 0 THEN i.id END ASC,
    CASE WHEN o.descending = 1 THEN i.id END DESC
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);
