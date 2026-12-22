-- name: CountAccounts :one
SELECT COUNT(*) FROM accounts;

-- name: CountAdmins :one
SELECT COUNT(*) FROM accounts WHERE role = 'admin';

-- name: CreateAccount :one
INSERT INTO accounts (name, role, created_at) VALUES (?, ?, ?) RETURNING *;

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = ?;

-- name: ListAccounts :many
SELECT * FROM accounts ORDER BY id;

-- name: SetAccountRole :exec
UPDATE accounts SET role = ? WHERE id = ?;

-- name: SetAccountName :exec
UPDATE accounts SET name = ? WHERE id = ?;

-- name: DeleteAccount :exec
DELETE FROM accounts WHERE id = ?;

-- name: GetIdentity :one
SELECT * FROM forge_identities WHERE forge = ? AND forge_user_id = ?;

-- name: GetIdentityByID :one
SELECT * FROM forge_identities WHERE id = ?;

-- name: ListAccountForgeIdentities :many
SELECT * FROM forge_identities WHERE account_id = ? AND forge = ? ORDER BY updated_at DESC, id;

-- name: CountAccountIdentities :one
SELECT COUNT(*) FROM forge_identities WHERE account_id = ?;

-- name: DeleteAccountIdentity :execrows
DELETE FROM forge_identities WHERE id = ? AND account_id = ?;

-- name: ListAccountIdentities :many
SELECT * FROM forge_identities WHERE account_id = ? ORDER BY id;

-- name: CreateIdentity :one
INSERT INTO forge_identities (account_id, forge, forge_user_id, username, access_token, refresh_token, token_expiry, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: UpdateIdentityLogin :exec
UPDATE forge_identities SET username = ?, access_token = ?, refresh_token = ?, token_expiry = ?, updated_at = ? WHERE id = ?;

-- Stores refreshed tokens, unless the ones they were refreshed from were discarded or replaced meanwhile.
-- name: UpdateIdentityTokens :execrows
UPDATE forge_identities SET access_token = ?, refresh_token = ?, token_expiry = ?, updated_at = ?
WHERE id = ? AND access_token = sqlc.arg(refreshed_from);

-- name: ClearAccountForgeTokens :exec
UPDATE forge_identities SET access_token = NULL, refresh_token = NULL, token_expiry = NULL WHERE account_id = ?;

-- name: CountAccountsPage :one
SELECT COUNT(*) FROM accounts a
WHERE CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(a.name || ' ' || a.role || ' ' || a.id), CAST(sqlc.arg(search) AS TEXT)) > 0
    OR EXISTS (SELECT 1 FROM forge_identities i WHERE i.account_id = a.id AND instr(fp_fold(i.forge || '/' || i.username), CAST(sqlc.arg(search) AS TEXT)) > 0);

-- name: ListAccountsPage :many
SELECT a.* FROM accounts a
CROSS JOIN (SELECT CAST(sqlc.arg(sort) AS TEXT) AS sort_by, CAST(sqlc.arg(descending) AS INTEGER) AS descending) o
WHERE CAST(sqlc.arg(search) AS TEXT) = '' OR instr(fp_fold(a.name || ' ' || a.role || ' ' || a.id), CAST(sqlc.arg(search) AS TEXT)) > 0
    OR EXISTS (SELECT 1 FROM forge_identities i WHERE i.account_id = a.id AND instr(fp_fold(i.forge || '/' || i.username), CAST(sqlc.arg(search) AS TEXT)) > 0)
ORDER BY
    CASE WHEN o.descending = 0 AND o.sort_by = 'name' THEN fp_fold(a.name) END ASC,
    CASE WHEN o.descending = 1 AND o.sort_by = 'name' THEN fp_fold(a.name) END DESC,
    CASE WHEN o.descending = 0 AND o.sort_by = 'created_at' THEN a.created_at END ASC,
    CASE WHEN o.descending = 1 AND o.sort_by = 'created_at' THEN a.created_at END DESC,
    CASE WHEN o.descending = 0 THEN a.id END ASC,
    CASE WHEN o.descending = 1 THEN a.id END DESC
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: ListIdentitiesOfAccounts :many
SELECT * FROM forge_identities WHERE account_id IN (sqlc.slice(account_ids)) ORDER BY account_id, id;
