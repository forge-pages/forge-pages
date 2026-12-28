# Forge Pages provisions certificates before serving traffic

The production server terminates HTTPS with CertMagic. It uses Let's Encrypt, Porkbun DNS-01 for wildcards and HTTP-01 for individual names. One process knows which projects and claims exist, can wait for a usable certificate before activating a deployment, and can stop serving a released name immediately. Caddy stays in local development only.

## Why this design

A new preview should be ready when CI publishes its URL. Issuing on first access delayed that visitor and consumed an order per preview. A wildcard covers one label, so retaining [nested preview URLs](0003-hostname-scheme.md) costs one wildcard per project that has needed previews. Additional previews cost no orders. The trade-off is that project onboarding and disaster recovery still consume issuance capacity.

A dynamically configured Caddy container could also provision certificates ahead of time. It would require a DNS plugin, a privileged configuration channel and coordination to observe readiness across processes. Embedding CertMagic keeps publication and certificate readiness in the same process. We accept responsibility for HTTP serving, persistent private keys and the server's access to DNS credentials.

## Consequences

- SQLite describes the required names. CertMagic stores keys, accounts and certificates on disk and handles renewal. Incoming traffic cannot add names.
- Serve HTTP/1.1 and HTTP/2 with gzip and zstd. The original decision omitted HTTP/3. The [updated specification](../spec/10-managed-tls.md) adds it through quic-go. Alternative issuers and production proxy modes remain out of scope.
- Use one active server. Provision and reconcile outside write transactions and the repository's deploy lock, so a waiting preview never blocks production. A failed order affects only names that lack a usable certificate.
- The operator dedicates a DNS subtree to Forge Pages. Project records protect nested routing during DNS challenges. Keep access to the parent zone as narrow as Porkbun permits.
- Talk to Porkbun through a small client of our own. The libdns provider has no timeouts or cancellation and can't replace one record type with another.
- Plain HTTP without certificates exists only for base domains under `.localhost`. There is no setting that turns TLS off for a public domain.

See the [TLS and DNS specification](../spec/10-managed-tls.md) for boundaries, recovery and migration.
