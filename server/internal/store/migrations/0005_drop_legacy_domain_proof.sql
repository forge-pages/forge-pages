-- Domains verified before per-claim challenges existed no longer get a fallback proof.
ALTER TABLE domains DROP COLUMN legacy_proof;
