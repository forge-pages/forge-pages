-- ---- central browsers and their grants ----

-- name: GetViewerBrowserByHash :one
SELECT * FROM viewer_browsers WHERE token_hash = ? AND expires_at > sqlc.arg(now);

-- name: UpsertViewerBrowser :one
INSERT INTO viewer_browsers (token_hash, created_at, expires_at) VALUES (?, ?, ?)
ON CONFLICT (token_hash) DO UPDATE SET expires_at = max(viewer_browsers.expires_at, excluded.expires_at)
RETURNING *;

-- name: DeleteViewerBrowser :exec
DELETE FROM viewer_browsers WHERE id = ?;

-- name: UpsertViewerPasswordGrant :one
INSERT INTO viewer_password_grants (browser_id, project_id, policy_key, created_at, expires_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (browser_id, policy_key) DO UPDATE SET created_at = excluded.created_at, expires_at = excluded.expires_at
RETURNING *;

-- name: GetViewerPasswordGrant :one
SELECT * FROM viewer_password_grants WHERE browser_id = ? AND policy_key = ? AND expires_at > sqlc.arg(now);

-- name: GetViewerPasswordGrantByID :one
SELECT * FROM viewer_password_grants WHERE id = ?;

-- name: DeleteViewerPasswordGrant :exec
DELETE FROM viewer_password_grants WHERE browser_id = ? AND policy_key = ?;

-- name: DeleteViewerPasswordGrantsByPolicy :execrows
DELETE FROM viewer_password_grants WHERE policy_key = ?;

-- name: CreateViewerIdentity :one
INSERT INTO viewer_identities (browser_id, forge, forge_user_id, username, access_token, refresh_token, token_expiry, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetViewerIdentity :one
SELECT * FROM viewer_identities WHERE browser_id = ? AND forge = ? AND expires_at > sqlc.arg(now);

-- name: GetViewerIdentityByID :one
SELECT * FROM viewer_identities WHERE id = ?;

-- name: ListViewerIdentities :many
SELECT * FROM viewer_identities WHERE browser_id = ? AND expires_at > sqlc.arg(now) ORDER BY forge;

-- name: UpdateViewerIdentityTokens :exec
UPDATE viewer_identities SET access_token = ?, refresh_token = ?, token_expiry = ? WHERE id = ?;

-- name: DeleteViewerIdentity :exec
DELETE FROM viewer_identities WHERE browser_id = ? AND forge = ?;

-- name: DeleteViewerIdentityByID :exec
DELETE FROM viewer_identities WHERE id = ?;

-- ---- sign-in transactions ----

-- name: CreateViewerTransaction :execrows
INSERT INTO viewer_transactions (id, binding_hash, host, project_id, preview_number, return_path, created_at, expires_at)
SELECT sqlc.arg(id), sqlc.arg(binding_hash), sqlc.arg(host), sqlc.arg(project_id), sqlc.arg(preview_number),
    sqlc.arg(return_path), sqlc.arg(created_at), sqlc.arg(expires_at)
WHERE (SELECT COUNT(*) FROM viewer_transactions AS pending WHERE pending.expires_at > sqlc.arg(created_at)) < sqlc.arg(max_pending);

-- name: TrimViewerTransactions :execrows
-- Keeps a browser's newest pending sign-ins on a site host, so reloading a protected page can't pile
-- them up: older ones beyond keep go, except those that already issued a code.
DELETE FROM viewer_transactions
WHERE viewer_transactions.binding_hash = sqlc.arg(binding_hash) AND viewer_transactions.host = sqlc.arg(host)
  AND viewer_transactions.code_hash IS NULL
  AND viewer_transactions.id NOT IN (
    SELECT newest.id FROM viewer_transactions AS newest
    WHERE newest.binding_hash = sqlc.arg(binding_hash) AND newest.host = sqlc.arg(host)
    ORDER BY newest.created_at DESC, newest.rowid DESC LIMIT sqlc.arg(keep)
  );

-- name: GetViewerTransaction :one
SELECT * FROM viewer_transactions WHERE id = ? AND expires_at > sqlc.arg(now);

-- name: BindViewerTransaction :execrows
-- The first browser that opens a transaction owns it.
UPDATE viewer_transactions SET browser_hash = sqlc.arg(browser_hash)
WHERE id = sqlc.arg(id) AND expires_at > sqlc.arg(now) AND (browser_hash IS NULL OR browser_hash = sqlc.arg(browser_hash));

-- name: SetViewerTransactionOAuth :execrows
UPDATE viewer_transactions SET oauth_state = ?, pkce_verifier = ?, oauth_return = ?
WHERE id = ? AND browser_hash = ? AND expires_at > sqlc.arg(now);

-- name: GetViewerTransactionByState :one
SELECT * FROM viewer_transactions WHERE oauth_state = ? AND expires_at > sqlc.arg(now);

-- name: ClearViewerTransactionOAuth :execrows
-- Consumes an OAuth state: each one is used once.
UPDATE viewer_transactions SET oauth_state = NULL, pkce_verifier = NULL, oauth_return = NULL
WHERE id = ? AND oauth_state = ?;

-- name: IssueViewerCode :execrows
UPDATE viewer_transactions SET code_hash = ?, code_expires_at = ?, code_policy_key = ?, code_browser_id = ?,
    code_password_grant_id = ?, code_identity_id = ?
WHERE id = ? AND browser_hash = ? AND expires_at > sqlc.arg(now);

-- name: ConsumeViewerCode :one
-- Codes are single-use: redeeming one ends its transaction.
DELETE FROM viewer_transactions WHERE code_hash = ? AND code_expires_at > sqlc.arg(now)
    AND expires_at > sqlc.arg(now) RETURNING *;

-- name: DeleteEnvironmentViewerTransactions :exec
DELETE FROM viewer_transactions WHERE project_id = ? AND preview_number = ?;

-- ---- local sessions on site hosts ----

-- name: CreateViewerSession :one
INSERT INTO viewer_sessions (token_hash, host, project_id, preview_number, policy_key, browser_id, password_grant_id, identity_id, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetViewerSessionByHash :one
SELECT * FROM viewer_sessions WHERE token_hash = ? AND expires_at > sqlc.arg(now);

-- name: DeleteViewerSession :exec
DELETE FROM viewer_sessions WHERE id = ?;

-- name: DeleteViewerSessionsByPolicy :execrows
DELETE FROM viewer_sessions WHERE policy_key = ?;

-- name: DeleteBrowserPolicySessions :execrows
DELETE FROM viewer_sessions WHERE browser_id = ? AND policy_key = ?;

-- name: DeleteEnvironmentPolicySessions :execrows
-- Local sessions of one environment under a policy that other environments keep sharing.
DELETE FROM viewer_sessions WHERE project_id = ? AND preview_number = ? AND policy_key = ?;

-- name: DeleteEnvironmentViewerSessions :execrows
DELETE FROM viewer_sessions WHERE project_id = ? AND preview_number = ?;

-- ---- logout ----

-- name: CreateViewerLogoutTicket :exec
INSERT INTO viewer_logout_tickets (id, session_id, created_at, expires_at) VALUES (?, ?, ?, ?);

-- name: GetViewerLogoutTicket :one
SELECT t.id, t.expires_at, s.id AS session_id, s.host, s.project_id, s.preview_number, s.policy_key, s.browser_id,
    s.password_grant_id, s.identity_id
FROM viewer_logout_tickets t JOIN viewer_sessions s ON s.id = t.session_id
WHERE t.id = ? AND t.expires_at > sqlc.arg(now);

-- name: DeleteViewerLogoutTicket :exec
DELETE FROM viewer_logout_tickets WHERE id = ?;

-- name: AddViewerPolicyLogout :exec
INSERT INTO viewer_policy_logouts (browser_id, policy_key, created_at) VALUES (?, ?, ?)
ON CONFLICT (browser_id, policy_key) DO NOTHING;

-- name: DeleteViewerPolicyLogout :exec
DELETE FROM viewer_policy_logouts WHERE browser_id = ? AND policy_key = ?;

-- name: ViewerPolicyLoggedOut :one
SELECT COUNT(*) FROM viewer_policy_logouts WHERE browser_id = ? AND policy_key = ?;

-- ---- garbage collection ----

-- name: DeleteExpiredViewerTransactions :execrows
DELETE FROM viewer_transactions WHERE expires_at < ?;

-- name: DeleteExpiredViewerSessions :execrows
DELETE FROM viewer_sessions WHERE expires_at < ?;

-- name: DeleteExpiredViewerLogoutTickets :execrows
DELETE FROM viewer_logout_tickets WHERE expires_at < ?;

-- name: DeleteExpiredViewerPasswordGrants :execrows
DELETE FROM viewer_password_grants WHERE expires_at < ?;

-- name: DeleteExpiredViewerIdentities :execrows
DELETE FROM viewer_identities WHERE expires_at < ?;

-- name: DeleteExpiredViewerBrowsers :execrows
DELETE FROM viewer_browsers WHERE expires_at < ?;
