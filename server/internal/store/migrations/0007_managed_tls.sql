-- Managed TLS (spec 10): which certificates and DNS records the server wants, and what is left to
-- clean up. Certificates and keys live on disk, and readiness is derived from them, never stored here.

-- stable_id identifies a project across deletion and recreation: SQLite can reuse projects.id.
-- preview_wildcard is set by the first preview deploy and stays set until the project is deleted.
-- Server startup seeds it for existing active previews, because their TTL is in the server config.
-- names_checked tells whether the project's current name passed the DNS conflict check.
ALTER TABLE projects ADD COLUMN stable_id TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN preview_wildcard INTEGER NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN names_checked INTEGER NOT NULL DEFAULT 0;
UPDATE projects SET stable_id = lower(hex(randomblob(16)));
CREATE UNIQUE INDEX projects_stable_id ON projects (stable_id);

-- The previous primary domain, kept while it is listed and the configured primary isn't ready yet.
ALTER TABLE domains ADD COLUMN retained_primary INTEGER NOT NULL DEFAULT 0;

-- The name a project is being renamed to. token identifies one attempt. project_record,
-- wildcard_record and certificate tell which resources the attempt created.
-- Deleting a project with a reservation fails unless the reservation is released (and its cleanup
-- queued) first.
CREATE TABLE name_reservations (
    name            TEXT    NOT NULL PRIMARY KEY,
    project_id      INTEGER NOT NULL UNIQUE REFERENCES projects (id),
    token           TEXT    NOT NULL UNIQUE,
    names_checked   INTEGER NOT NULL DEFAULT 0,
    project_record  INTEGER NOT NULL DEFAULT 0,
    wildcard_record INTEGER NOT NULL DEFAULT 0,
    certificate     INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL
);

-- A name is either bound to a project or reserved for one, never both.
CREATE TRIGGER projects_name_insert BEFORE INSERT ON projects
WHEN EXISTS (SELECT 1 FROM name_reservations WHERE name = NEW.name)
BEGIN
    SELECT RAISE(ABORT, 'project name is reserved');
END;
CREATE TRIGGER projects_name_update BEFORE UPDATE OF name ON projects
WHEN EXISTS (SELECT 1 FROM name_reservations WHERE name = NEW.name AND project_id != NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'project name is reserved');
END;
CREATE TRIGGER name_reservations_insert BEFORE INSERT ON name_reservations
WHEN EXISTS (SELECT 1 FROM projects WHERE name = NEW.name)
BEGIN
    SELECT RAISE(ABORT, 'project name is in use');
END;

-- Names that were released but may still have DNS records or certificate files. The rows outlive
-- the projects, reservations and domain claims they come from, so there are no foreign keys.
-- owner is the former projects.stable_id, name_reservations.token or domains.challenge.
CREATE TABLE tls_cleanups (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    kind            TEXT    NOT NULL CHECK (kind IN ('project', 'domain')),
    name            TEXT    NOT NULL,
    owner           TEXT    NOT NULL,
    project_record  INTEGER NOT NULL,
    wildcard_record INTEGER NOT NULL,
    certificate     INTEGER NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT    NOT NULL DEFAULT '',
    next_attempt_at INTEGER NOT NULL,
    created_at      INTEGER NOT NULL
);
CREATE INDEX tls_cleanups_due ON tls_cleanups (next_attempt_at);
