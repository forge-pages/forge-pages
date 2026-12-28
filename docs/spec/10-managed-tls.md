# 10. Managed TLS and DNS

This is the agreed production design. Follow the [operator procedure](../guides/operator.md#first-upgrade-to-managed-tls) for the transition from Caddy. See [ADR-0004](../adr/0004-managed-tls.md) for the trade-offs.

## 10.1 Certificate inventory

Run one active server. SQLite supplies projects, preview requirements and domain claims. Configuration supplies the API and base names. Derive the following inventory at startup and after relevant changes. The example uses `pages.example.com` as both the base and public API host.

| Certificate name           | Required when                                                                                 | Let's Encrypt challenge |
| -------------------------- | --------------------------------------------------------------------------------------------- | ----------------------- |
| `pages.example.com`        | Always, for API and login                                                                     | HTTP-01                 |
| `*.pages.example.com`      | Always, for production sites                                                                  | Porkbun DNS-01          |
| `*.docs.pages.example.com` | From the first validated preview deployment attempt for project `docs` until project deletion | Porkbun DNS-01          |
| `docs.tool.com`            | While its own custom domain claim is verified                                                 | HTTP-01                 |

If the configured public hostname differs, cover it explicitly unless already covered. Never order duplicate names. For the standard layout the count is two plus the number of projects requiring preview wildcards plus verified custom domains. Deleting the last preview, TTL expiry and failed first publication all leave the project's requirement intact.

CertMagic manages renewals and stores ACME accounts, certificates and private keys under `<data_dir>/tls/` with access restricted to the server user. Keep staging and production state separate, including in-memory selection. Staging uses untrusted certificates. Never fall back to a different issuer or request a certificate in response to SNI or an HTTP Host header.

## 10.2 DNS authority

The operator configures the Porkbun zone (e.g. `example.com`), its base (e.g. `pages.example.com`) and the base and wildcard address records. Validate the zone relationship on DNS label boundaries. Generate absolute names from validated project labels and the base before converting to provider-relative names. Access Porkbun through our own client. Every request has a timeout and can be cancelled. A zone credential grants broader access than the application's authority.

| Name relative to the base | Policy                                                                          |
| ------------------------- | ------------------------------------------------------------------------------- |
| Base itself and `*`       | Operator controls routing. Never change these records.                          |
| `_acme-challenge`         | Exclusive temporary TXT space for the production wildcard.                      |
| `docs` and `*.docs`       | Once previews are required, ensure one CNAME at each name pointing to the base. |
| `_acme-challenge.docs`    | Exclusive temporary TXT space for the project wildcard.                         |
| Other names and types     | Leave untouched, including parent-zone mail records and custom domains.         |

A wildcard DNS answer depends on the closest existing ancestor. Adding `_acme-challenge.docs` creates an intermediate node that can suppress answers from the operator's wildcard ([RFC 4592 §3.3](https://www.rfc-editor.org/rfc/rfc4592#section-3.3)). Establish the project CNAME first, then its wildcard, before presenting the challenge. Keep both through renewal.

The project wildcard also answers for `_acme-challenge.docs` while no TXT record exists, and recursive resolvers cache that CNAME. Check challenge propagation against the zone's authoritative nameservers only.

Production-only projects normally use the operator's wildcard without extra records.

**Registration.** Inspect exact provider records at the prospective project and wildcard names, excluding synthesized wildcard answers. Block incompatible names before binding, including collisions that would prevent a future preview. Report the conflict and suggest another project name. If the provider cannot be checked, fail registration without claiming the name. Matching records in the dedicated namespace can be reused. Record that the project passed the check. Existing ready deployments require no synchronous Porkbun lookup.

**Existing projects.** Projects created before managed TLS never passed this check. Report conflicts at their names in the logs and TLS status, and change nothing. Once no conflict remains, record the check as passed. Until then a first preview fails with the conflict.

**Rename.** Reserve the candidate name and apply the registration conflict check. Keep serving the old hosts while preparing the replacement. If the project requires a preview wildcard, provision both CNAMEs and the wildcard before switching. Recheck the current requirement and reservation under the repository lock. Commit the name and deployment together. Only then release the old name without redirects and queue its cleanup. On failure, timeout or supersession, keep the old binding, release the reservation and clean up only resources created for this attempt. A late certificate cannot complete a rename.

**Repair.** Once the check has passed, reconcile the reserved names against their intended routing. For projects requiring explicit records, recreate missing CNAMEs and correct conflicting A, AAAA or CNAME records. For production-only projects, remove conflicting managed address records so the operator wildcard can answer again. Leave compatible routing in place. Never provision a wildcard certificate until a preview deployment needs it. Never delete unrelated record types to make a CNAME possible. Surface such conflicts. Scope every mutation to the exact approved owner name and type. Reserve challenge TXT names exclusively for ACME, serialize work for each name and clean up temporary values even after failures. Cleanup may delete all TXT values at a challenge owner by name and type. Never share those owners with another ACME client or store unrelated values there. No record ownership table is required.

**Removal.** Stop routing, serving and renewing released names immediately. Retire unreferenced certificate material without routine revocation. Queue failed cleanup durably. Remove only matching managed project records, rechecking current project identity and desired state before each destructive retry. A stale job must never touch a recreated project's records. Domain release and project deletion never modify custom-domain DNS.

## 10.3 Serving and readiness

Expose TCP 80 and 443, plus the UDP port from `public_url` (default 443) for HTTP/3 on all domains. Serve active HTTP-01 challenges before redirects on port 80. Redirect normal HTTP requests for recognized hosts to HTTPS, preserving path and query. Return `404` for everything else on port 80, including requests by IP address. Never serve the API or a site there. Only route known hosts. A valid wildcard can permit a handshake for an unknown project or preview, which gets the generic 404. Reject handshakes without suitable coverage. Never use a default site or another tenant's certificate.

Support HTTP/1.1, HTTP/2 and HTTP/3 with gzip and zstd negotiation. Preserve content negotiation, cache validators, HEAD, conditional and byte-range semantics. Skip already encoded bodies and partial responses. Keep internal diagnostics private.

A name is ready when the server has loaded a currently valid certificate and key covering that name and required routing records have been provisioned. Do not require a public request back to the server. A healthy cached certificate remains usable during provider outages. Deployment activation follows [§3.5](03-deployments.md#35-activation-retention-rollback).

A verified custom claim starts asynchronous HTTP-01 issuance. Serve and redirect only while both verified and ready. DNS grace periods still apply independently. On expiry or missing material, withdraw that host and recompute the production URL immediately. Recovery restores eligibility automatically. See [§4.3](04-routing-and-serving.md#43-custom-domains).

## 10.4 Reconciliation and failure

Start listeners and load usable material before waiting on network work. Reconcile on startup, changes, periodic checks and administrator retry. Coalesce work by certificate name and respect issuer retry limits. Check current intent again after asynchronous work, including domain removal or reassignment.

Each certificate has one retry owner. Forge Pages owns first issuance: one attempt at a time, with bounded exponential backoff and a recorded next attempt time. CertMagic owns renewal once a certificate is loaded. Retries stay on the configured Let's Encrypt environment. An administrator retry skips the Forge Pages backoff but not the issuer's limits.

| Condition                            | Result                                                                                                                 |
| ------------------------------------ | ---------------------------------------------------------------------------------------------------------------------- |
| Missing required production settings | Fail configuration validation before serving.                                                                          |
| Missing API certificate              | Public API unavailable, other covered hosts and local diagnostics remain usable.                                       |
| Porkbun unavailable                  | New registrations and renames fail and DNS work retries. Existing covered sites and independent HTTP-01 work continue. |
| ACME unavailable                     | Keep serving valid certificates. Missing or expired names wait for recovery.                                           |
| Degraded coverage or failed renewal  | Report affected names and errors to operators. Liveness stays independent.                                             |

Emit structured logs on state changes, failures and recovery. Report expiry and renewal trouble before coverage lapses. Never log credentials, private keys or challenge secrets. See [CLI and API](06-cli-and-api.md) for status visibility and retry permissions. No metrics or notification service is required.

## 10.5 Upgrade and recovery

For existing databases, seed preview requirements from active previews once. A project with only expired or deleted previews waits until its next preview. Enqueue all verified claims and resume checking unverified ones. Preserve existing deployments, names and URLs without CI reruns. Rerunning startup must never clear a stored requirement.

Back up durable TLS state alongside SQLite and deployment files. Exclude locks and temporary files. Restore with restrictive permissions and validate material against current desired names and issuer environment. Accept legacy snapshots without TLS state and reconcile missing certificates. Keep staging isolated during restore. The [operator guide](../guides/operator.md) covers the maintenance window and rollback.
