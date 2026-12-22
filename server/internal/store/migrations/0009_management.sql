ALTER TABLE sessions ADD COLUMN client TEXT NOT NULL DEFAULT 'cli';

CREATE TABLE browser_logins (
    state_hash TEXT PRIMARY KEY,
    binding_hash TEXT NOT NULL,
    forge TEXT NOT NULL,
    verifier TEXT NOT NULL,
    invite_hash TEXT,
    link_session TEXT REFERENCES sessions(token_hash) ON DELETE CASCADE,
    return_to TEXT NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX browser_login_expiry ON browser_logins(expires_at);
