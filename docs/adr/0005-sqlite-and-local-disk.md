# State in SQLite, site files on local disk

All state (accounts, namespaces, projects, name and domain bindings, deployment metadata, tokens) lives in one SQLite file. Deployments are extracted into per-deployment directories under the data dir and activated by an atomic pointer swap in the DB. This makes the whole server one volume to back up and needs no extra containers, which fits the "really simple to self-host" goal. It also means v1 is single-node.

## Consequences

- Horizontal scaling or HA needs Postgres and S3-compatible storage later. Database access goes through the sqlc-generated queries (`server/internal/store`), and the on-disk layout of the data dir is owned by one package (`server/internal/sitestore`: deployment directories, upload staging, backup and restore paths). Neither is an interface yet; they are the seams a second storage backend would be cut along.
- Backups (`forge-pages-server backup`) and restores (`forge-pages-server restore`) copy the database and the deployment directories together, using the same layout.
