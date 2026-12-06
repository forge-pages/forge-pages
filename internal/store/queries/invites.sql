-- name: CreateInvite :one
INSERT INTO invites (code_hash, role, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?) RETURNING *;

-- name: GetInviteByHash :one
SELECT * FROM invites WHERE code_hash = ?;

-- name: ListInvites :many
SELECT * FROM invites ORDER BY id;

-- name: RedeemInvite :execrows
UPDATE invites SET redeemed_at = ?, redeemed_by = ? WHERE id = ? AND redeemed_at IS NULL AND expires_at > ?;

-- name: DeleteInvite :execrows
DELETE FROM invites WHERE id = ?;

-- name: DeleteStaleInvites :execrows
DELETE FROM invites WHERE expires_at < ?;
