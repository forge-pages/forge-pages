-- Pending requests predate the separate browser and polling credentials.
DELETE FROM login_requests;
ALTER TABLE login_requests RENAME COLUMN invite_code TO invite_hash;
ALTER TABLE login_requests RENAME COLUMN session_token TO oauth_token;
ALTER TABLE login_requests ADD COLUMN browser_handle TEXT;
ALTER TABLE login_requests ADD COLUMN confirmation_hash TEXT;
CREATE UNIQUE INDEX login_requests_browser_handle ON login_requests (browser_handle);
CREATE INDEX login_requests_expiry ON login_requests (expires_at);
