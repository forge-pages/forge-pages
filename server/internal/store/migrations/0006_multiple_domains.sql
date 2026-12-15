-- A project can have several custom domains (ADR-0010). position is the domain's index in the
-- repo config's list; position 0 is the primary domain. needs_txt and needs_routing tell which DNS
-- records the last check found missing or wrong (both until the first check).
CREATE TABLE domains_new (
    id              INTEGER PRIMARY KEY,
    project_id      INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    domain          TEXT    NOT NULL,
    verified        INTEGER NOT NULL DEFAULT 0,
    verified_at     INTEGER,
    last_checked_at INTEGER,
    failing_since   INTEGER,
    last_error      TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    challenge       TEXT    NOT NULL DEFAULT '',
    position        INTEGER NOT NULL DEFAULT 0,
    needs_txt       INTEGER NOT NULL DEFAULT 1,
    needs_routing   INTEGER NOT NULL DEFAULT 1,
    UNIQUE (project_id, domain)
);
INSERT INTO domains_new (id, project_id, domain, verified, verified_at, last_checked_at, failing_since, last_error, created_at, challenge, needs_txt, needs_routing)
SELECT id, project_id, domain, verified, verified_at, last_checked_at, failing_since, last_error, created_at, challenge, 1 - verified, 1 - verified FROM domains;
DROP TABLE domains;
ALTER TABLE domains_new RENAME TO domains;
-- The first project to verify a domain owns it.
CREATE UNIQUE INDEX domains_verified_unique ON domains (domain) WHERE verified = 1;
CREATE UNIQUE INDEX domains_challenge ON domains (challenge);
