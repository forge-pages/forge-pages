ALTER TABLE domains ADD COLUMN challenge TEXT NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN legacy_proof INTEGER NOT NULL DEFAULT 0;

UPDATE domains SET challenge = lower(hex(randomblob(16))), legacy_proof = verified;
CREATE UNIQUE INDEX domains_challenge ON domains (challenge);
