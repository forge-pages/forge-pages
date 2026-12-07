-- name: CreateSession :one
INSERT INTO sessions (token_hash, account_id, created_at, expires_at, last_used_at) VALUES (?, ?, ?, ?, ?) RETURNING *;

-- name: GetSessionByHash :one
SELECT * FROM sessions WHERE token_hash = ?;

-- name: TouchSession :exec
UPDATE sessions SET last_used_at = ? WHERE id = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = ?;

-- name: DeleteAccountSessions :exec
DELETE FROM sessions WHERE account_id = ?;

-- name: CountAccountSessions :one
SELECT COUNT(*) FROM sessions WHERE account_id = ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < ?;

-- name: CreateLoginRequest :execrows
INSERT INTO login_requests (id, forge, kind, invite_hash, link_account_id, browser_handle, poll_interval, created_at, expires_at)
SELECT sqlc.arg(id), sqlc.arg(forge), sqlc.arg(kind), sqlc.narg(invite_hash), sqlc.narg(link_account_id),
    sqlc.narg(browser_handle), sqlc.arg(poll_interval), sqlc.arg(created_at), sqlc.arg(expires_at)
WHERE (SELECT COUNT(*) FROM login_requests AS pending WHERE pending.expires_at > sqlc.arg(created_at)) < sqlc.arg(max_pending);

-- name: GetLoginRequest :one
SELECT * FROM login_requests WHERE id = ?;

-- name: GetLoginRequestByBrowserHandle :one
SELECT * FROM login_requests WHERE browser_handle = ?;

-- name: GetLoginRequestByState :one
SELECT * FROM login_requests WHERE oauth_state = ?;

-- name: SetLoginRequestPKCE :execrows
UPDATE login_requests SET oauth_state = ?, pkce_verifier = ? WHERE id = ? AND oauth_state IS NULL AND status = 'pending';

-- name: SetLoginRequestDevice :exec
UPDATE login_requests SET device_code = ?, poll_interval = ?, expires_at = ? WHERE id = ?;

-- name: ClaimDevicePoll :execrows
UPDATE login_requests SET next_poll_at = sqlc.arg(now) + poll_interval
WHERE id = sqlc.arg(id) AND kind = 'device' AND status = 'pending' AND expires_at > sqlc.arg(now)
    AND device_code IS NOT NULL AND next_poll_at <= sqlc.arg(now);

-- name: SetLoginRequestPoll :exec
UPDATE login_requests SET poll_interval = ?, next_poll_at = ? WHERE id = ?;

-- name: CompleteBrowserLogin :execrows
UPDATE login_requests SET status = 'done', oauth_token = ?, confirmation_hash = ?, pkce_verifier = NULL
WHERE oauth_state = ? AND status = 'pending' AND expires_at > sqlc.arg(now);

-- name: ConsumeBrowserLogin :one
DELETE FROM login_requests WHERE id = ? AND kind = 'browser' AND status = 'done'
    AND confirmation_hash = ? AND expires_at > sqlc.arg(now) RETURNING *;

-- name: FailLoginRequest :exec
UPDATE login_requests SET status = 'failed', error_code = ?, error_message = ?, device_code = NULL, pkce_verifier = NULL
WHERE id = ? AND status = 'pending';

-- name: DeleteLoginRequest :exec
DELETE FROM login_requests WHERE id = ?;

-- name: DeleteExpiredLoginRequests :execrows
DELETE FROM login_requests WHERE expires_at < ?;
