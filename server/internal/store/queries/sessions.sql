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

-- name: CreateLoginRequest :exec
INSERT INTO login_requests (id, forge, kind, invite_code, link_account_id, device_code, poll_interval, next_poll_at, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetLoginRequest :one
SELECT * FROM login_requests WHERE id = ?;

-- name: GetLoginRequestByState :one
SELECT * FROM login_requests WHERE oauth_state = ?;

-- name: SetLoginRequestPKCE :exec
UPDATE login_requests SET oauth_state = ?, pkce_verifier = ? WHERE id = ?;

-- name: SetLoginRequestPoll :exec
UPDATE login_requests SET poll_interval = ?, next_poll_at = ? WHERE id = ?;

-- name: CompleteLoginRequest :exec
UPDATE login_requests SET status = 'done', session_token = ?, device_code = NULL, pkce_verifier = NULL WHERE id = ?;

-- name: FailLoginRequest :exec
UPDATE login_requests SET status = 'failed', error_code = ?, error_message = ?, device_code = NULL, pkce_verifier = NULL WHERE id = ?;

-- name: DeleteLoginRequest :exec
DELETE FROM login_requests WHERE id = ?;

-- name: DeleteExpiredLoginRequests :execrows
DELETE FROM login_requests WHERE expires_at < ?;
