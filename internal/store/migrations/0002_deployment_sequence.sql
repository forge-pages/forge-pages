-- Reserve IDs in a separate commit before publishing. Failed deployments must
-- never allow a later deployment to inherit a directory or cached config.
CREATE TABLE deployment_sequence (
    last_id INTEGER NOT NULL
);

INSERT INTO deployment_sequence (last_id) SELECT COALESCE(MAX(id), 0) FROM deployments;
