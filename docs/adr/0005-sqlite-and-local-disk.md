# State in SQLite, site files on local disk

Application state (TLS requirements, accounts, namespaces, projects, name and domain bindings, deployment metadata, tokens) lives in one SQLite file. Deployments are extracted into per-deployment directories under the data dir and activated by an atomic pointer swap in the DB. This makes the whole server one volume to back up and needs no extra containers, which fits the "really simple to self-host" goal. It also means v1 is single-node.

## Consequences

- One active instance owns the volume. SQLite records desired names and pending cleanup. CertMagic owns private material in `tls/`. The site store owns deployment files and staging directories.
- Backups (`forge-pages-server backup`) and restores (`forge-pages-server restore`) copy the database, deployment directories and persistent TLS state together. Legacy backups without certificates trigger reconciliation. See [recovery](../spec/10-managed-tls.md#105-upgrade-and-recovery).
