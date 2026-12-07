-- Initial schema: every v1 table. Timestamps are unix seconds (UTC).

CREATE TABLE accounts (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    role       TEXT    NOT NULL CHECK (role IN ('admin', 'member')),
    created_at INTEGER NOT NULL
);

CREATE TABLE forge_identities (
    id            INTEGER PRIMARY KEY,
    account_id    INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    forge         TEXT    NOT NULL,
    forge_user_id TEXT    NOT NULL,
    username      TEXT    NOT NULL,
    access_token  BLOB,
    refresh_token BLOB,
    token_expiry  INTEGER,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    UNIQUE (forge, forge_user_id)
);
CREATE INDEX forge_identities_account ON forge_identities (account_id);

CREATE TABLE invites (
    id          INTEGER PRIMARY KEY,
    code_hash   TEXT    NOT NULL UNIQUE,
    role        TEXT    NOT NULL CHECK (role IN ('admin', 'member')),
    created_by  INTEGER REFERENCES accounts (id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    redeemed_at INTEGER,
    redeemed_by INTEGER REFERENCES accounts (id) ON DELETE SET NULL
);

CREATE TABLE sessions (
    id           INTEGER PRIMARY KEY,
    token_hash   TEXT    NOT NULL UNIQUE,
    account_id   INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL
);
CREATE INDEX sessions_account ON sessions (account_id);

-- Pending human logins (device flow or browser + PKCE).
CREATE TABLE login_requests (
    id              TEXT PRIMARY KEY,
    forge           TEXT    NOT NULL,
    kind            TEXT    NOT NULL CHECK (kind IN ('device', 'browser')),
    invite_code     TEXT,
    link_account_id INTEGER REFERENCES accounts (id) ON DELETE CASCADE,
    device_code     TEXT,
    poll_interval   INTEGER NOT NULL DEFAULT 5,
    next_poll_at    INTEGER NOT NULL DEFAULT 0,
    oauth_state     TEXT UNIQUE,
    pkce_verifier   TEXT,
    status          TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'failed')),
    error_code      TEXT,
    error_message   TEXT,
    session_token   BLOB,
    created_at      INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL
);

CREATE TABLE namespaces (
    id                 INTEGER PRIMARY KEY,
    forge              TEXT    NOT NULL,
    forge_namespace_id TEXT    NOT NULL,
    path               TEXT    NOT NULL,
    kind               TEXT    NOT NULL CHECK (kind IN ('user', 'org')),
    enabled_by         INTEGER REFERENCES accounts (id) ON DELETE SET NULL,
    enabled_at         INTEGER NOT NULL,
    checked_at         INTEGER,
    UNIQUE (forge, forge_namespace_id)
);

-- Forge identities that proved they own/administer an enabled namespace (ADR-0009).
CREATE TABLE namespace_members (
    namespace_id INTEGER NOT NULL REFERENCES namespaces (id) ON DELETE CASCADE,
    identity_id  INTEGER NOT NULL REFERENCES forge_identities (id) ON DELETE CASCADE,
    joined_at    INTEGER NOT NULL,
    PRIMARY KEY (namespace_id, identity_id)
);
CREATE INDEX namespace_members_identity ON namespace_members (identity_id);

CREATE TABLE projects (
    id                   INTEGER PRIMARY KEY,
    forge                TEXT    NOT NULL,
    forge_repo_id        TEXT    NOT NULL,
    repo_path            TEXT    NOT NULL,
    namespace_id         TEXT    NOT NULL,
    namespace_path       TEXT    NOT NULL,
    name                 TEXT    NOT NULL UNIQUE,
    production_branch    TEXT    NOT NULL DEFAULT 'main',
    active_deployment_id INTEGER REFERENCES deployments (id) ON DELETE SET NULL,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    UNIQUE (forge, forge_repo_id)
);

CREATE TABLE previews (
    id                   INTEGER PRIMARY KEY,
    project_id           INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number               INTEGER NOT NULL,
    active_deployment_id INTEGER REFERENCES deployments (id) ON DELETE SET NULL,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    UNIQUE (project_id, number)
);

CREATE TABLE deployments (
    id             INTEGER PRIMARY KEY,
    project_id     INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    environment    TEXT    NOT NULL,
    preview_number INTEGER,
    status         TEXT    NOT NULL CHECK (status IN ('staging', 'active', 'inactive')),
    commit_sha     TEXT    NOT NULL DEFAULT '',
    ref            TEXT    NOT NULL DEFAULT '',
    config         TEXT    NOT NULL DEFAULT '{}',
    file_count     INTEGER NOT NULL DEFAULT 0,
    size_bytes     INTEGER NOT NULL DEFAULT 0,
    created_by     TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);
CREATE INDEX deployments_project_env ON deployments (project_id, environment, created_at);

CREATE TABLE domains (
    id              INTEGER PRIMARY KEY,
    project_id      INTEGER NOT NULL UNIQUE REFERENCES projects (id) ON DELETE CASCADE,
    domain          TEXT    NOT NULL,
    verified        INTEGER NOT NULL DEFAULT 0,
    verified_at     INTEGER,
    last_checked_at INTEGER,
    failing_since   INTEGER,
    last_error      TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL
);
-- The first project to verify a domain owns it.
CREATE UNIQUE INDEX domains_verified_unique ON domains (domain) WHERE verified = 1;
CREATE INDEX domains_domain ON domains (domain);

CREATE TABLE deploy_tokens (
    id               INTEGER PRIMARY KEY,
    token_hash       TEXT    NOT NULL UNIQUE,
    forge            TEXT    NOT NULL,
    forge_repo_id    TEXT    NOT NULL,
    repo_path        TEXT    NOT NULL,
    namespace_id     TEXT    NOT NULL,
    namespace_path   TEXT    NOT NULL,
    description      TEXT    NOT NULL DEFAULT '',
    allow_production INTEGER NOT NULL DEFAULT 0,
    created_by       INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at       INTEGER NOT NULL,
    expires_at       INTEGER,
    last_used_at     INTEGER
);
CREATE INDEX deploy_tokens_repo ON deploy_tokens (forge, forge_repo_id);
