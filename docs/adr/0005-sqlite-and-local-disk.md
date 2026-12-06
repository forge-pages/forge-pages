# State in SQLite, site files on local disk

All state (accounts, namespaces, projects, name and domain bindings, deployment metadata, tokens) lives in one SQLite file. Deployments are extracted into per-deployment directories under the data dir and activated by an atomic pointer swap in the DB. This makes the whole server one volume to back up and needs no extra containers, which fits the "really simple to self-host" goal. It also means v1 is single-node.

## Consequences

- Horizontal scaling or HA needs Postgres and S3-compatible storage later. Storage access goes through an interface so that's a swap, not a rewrite.
