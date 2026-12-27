-- The CI run a deployment came from (oidc.Run), as JSON: '' for project tokens and for deployments
-- from before this column.
ALTER TABLE deployments ADD COLUMN ci TEXT NOT NULL DEFAULT '';
