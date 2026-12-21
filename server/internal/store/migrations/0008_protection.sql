-- Environment protection (spec 11). Existing deployments stay public: without access_policies rows
-- every environment follows the server defaults, which start at public.

-- Project tokens (spec 11.5, ADR-0012): deploy tokens keep their hashes, IDs, creators, timestamps,
-- descriptions and expiry. Every token may deploy previews; only the ones that could deploy
-- production keep that. No token gets read access. scopes is a space-separated set.
-- preview_number restricts every preview operation to one pull/merge request.
ALTER TABLE deploy_tokens ADD COLUMN scopes TEXT NOT NULL DEFAULT '';
ALTER TABLE deploy_tokens ADD COLUMN preview_number INTEGER CHECK (preview_number IS NULL OR preview_number > 0);
UPDATE deploy_tokens SET scopes = CASE WHEN allow_production = 1 THEN 'preview:deploy production:deploy' ELSE 'preview:deploy' END;
ALTER TABLE deploy_tokens DROP COLUMN allow_production;
CREATE INDEX deploy_tokens_creator ON deploy_tokens (created_by);
CREATE INDEX deploy_tokens_preview ON deploy_tokens (forge, forge_repo_id, preview_number) WHERE preview_number IS NOT NULL;

-- Live access policies, separate from deployments. A missing row means inherit. target is the
-- project's production, its preview default ('previews') or one PR ('preview', with
-- preview_number). revision is random and changes with every write: grants record the revision they
-- were issued for, so a rewritten, deleted or recreated policy never accepts old grants.
-- pending_until is set while a PR override waits for the PR's first deployment.
CREATE TABLE access_policies (
    id             INTEGER PRIMARY KEY,
    project_id     INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    target         TEXT    NOT NULL CHECK (target IN ('production', 'previews', 'preview')),
    preview_number INTEGER NOT NULL DEFAULT 0,
    mode           TEXT    NOT NULL CHECK (mode IN ('public', 'private', 'password')),
    password_hash  TEXT,
    revision       TEXT    NOT NULL UNIQUE,
    pending_until  INTEGER,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    CHECK ((target = 'preview') = (preview_number > 0)),
    CHECK ((mode = 'password') = (password_hash IS NOT NULL)),
    CHECK (pending_until IS NULL OR target = 'preview'),
    UNIQUE (project_id, target, preview_number)
);
CREATE INDEX access_policies_pending ON access_policies (pending_until) WHERE pending_until IS NOT NULL;

-- Viewer state (spec 11.4). A viewer browser is the central cookie on the public_url host. It holds
-- password grants and forge sign-ins; local sessions on site hosts derive from them and never outlive
-- them. Rows exist only once a browser holds a grant.
CREATE TABLE viewer_browsers (
    id         INTEGER PRIMARY KEY,
    token_hash TEXT    NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX viewer_browsers_expiry ON viewer_browsers (expires_at);

-- policy_key identifies the policy and revision a password was verified for.
CREATE TABLE viewer_password_grants (
    id         INTEGER PRIMARY KEY,
    browser_id INTEGER NOT NULL REFERENCES viewer_browsers (id) ON DELETE CASCADE,
    project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    policy_key TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    UNIQUE (browser_id, policy_key)
);
CREATE INDEX viewer_password_grants_policy ON viewer_password_grants (policy_key);
CREATE INDEX viewer_password_grants_project ON viewer_password_grants (project_id);
CREATE INDEX viewer_password_grants_expiry ON viewer_password_grants (expires_at);

-- A browser's sign-in on one forge, with its OAuth tokens sealed by the server's encryption key.
-- Separate from management identities: it never creates, links or bootstraps an account.
CREATE TABLE viewer_identities (
    id            INTEGER PRIMARY KEY,
    browser_id    INTEGER NOT NULL REFERENCES viewer_browsers (id) ON DELETE CASCADE,
    forge         TEXT    NOT NULL,
    forge_user_id TEXT    NOT NULL,
    username      TEXT    NOT NULL,
    access_token  BLOB,
    refresh_token BLOB,
    token_expiry  INTEGER,
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    UNIQUE (browser_id, forge)
);
CREATE INDEX viewer_identities_expiry ON viewer_identities (expires_at);

-- A sign-in for one destination. id, binding_hash (the fp_login cookie on the site host),
-- browser_hash (the central cookie, bound on first use), oauth_state and code_hash are hashes.
-- return_path is the local path and query to return to. oauth_return is the transaction's public ID,
-- sealed, for the redirect after the forge sign-in.
CREATE TABLE viewer_transactions (
    id                     TEXT    PRIMARY KEY,
    binding_hash           TEXT    NOT NULL,
    browser_hash           TEXT,
    host                   TEXT    NOT NULL,
    project_id             INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    preview_number         INTEGER NOT NULL DEFAULT 0,
    return_path            TEXT    NOT NULL,
    oauth_state            TEXT UNIQUE,
    pkce_verifier          TEXT,
    oauth_return           BLOB,
    code_hash              TEXT UNIQUE,
    code_expires_at        INTEGER,
    code_policy_key        TEXT,
    code_browser_id        INTEGER REFERENCES viewer_browsers (id) ON DELETE CASCADE,
    code_password_grant_id INTEGER REFERENCES viewer_password_grants (id) ON DELETE CASCADE,
    code_identity_id       INTEGER REFERENCES viewer_identities (id) ON DELETE CASCADE,
    created_at             INTEGER NOT NULL,
    expires_at             INTEGER NOT NULL
);
CREATE INDEX viewer_transactions_expiry ON viewer_transactions (expires_at);
CREATE INDEX viewer_transactions_project ON viewer_transactions (project_id);
CREATE INDEX viewer_transactions_binding ON viewer_transactions (binding_hash, host);

-- A local session on one site host, derived from a central password grant or forge sign-in.
CREATE TABLE viewer_sessions (
    id                INTEGER PRIMARY KEY,
    token_hash        TEXT    NOT NULL UNIQUE,
    host              TEXT    NOT NULL,
    project_id        INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    preview_number    INTEGER NOT NULL DEFAULT 0,
    policy_key        TEXT    NOT NULL,
    browser_id        INTEGER NOT NULL REFERENCES viewer_browsers (id) ON DELETE CASCADE,
    password_grant_id INTEGER REFERENCES viewer_password_grants (id) ON DELETE CASCADE,
    identity_id       INTEGER REFERENCES viewer_identities (id) ON DELETE CASCADE,
    created_at        INTEGER NOT NULL,
    expires_at        INTEGER NOT NULL,
    CHECK ((password_grant_id IS NULL) != (identity_id IS NULL))
);
CREATE INDEX viewer_sessions_policy ON viewer_sessions (policy_key);
CREATE INDEX viewer_sessions_browser ON viewer_sessions (browser_id);
CREATE INDEX viewer_sessions_project ON viewer_sessions (project_id, preview_number);
CREATE INDEX viewer_sessions_expiry ON viewer_sessions (expires_at);

-- A logout started on a site host, finished on the public_url host. id is a hash.
CREATE TABLE viewer_logout_tickets (
    id         TEXT    PRIMARY KEY,
    session_id INTEGER NOT NULL REFERENCES viewer_sessions (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX viewer_logout_tickets_expiry ON viewer_logout_tickets (expires_at);

-- Policies a browser logged out of: no automatic sign-in until the viewer confirms an account.
CREATE TABLE viewer_policy_logouts (
    browser_id INTEGER NOT NULL REFERENCES viewer_browsers (id) ON DELETE CASCADE,
    policy_key TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (browser_id, policy_key)
);
