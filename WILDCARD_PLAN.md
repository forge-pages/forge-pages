# Wildcard TLS implementation plan

**Status — agreed design, implementation pending.** This is a sequence of changes to the current Go server, CLI and infrastructure. All boxes start unchecked. See [managed TLS and DNS](docs/spec/10-managed-tls.md), [ADR-0004](docs/adr/0004-managed-tls.md) and the [operator guide](docs/guides/operator.md). The new API paths, listener settings and rename handoff are proposed implementation details.

## Outcome

Keep `docs.pages.example.com` and `pr-42.docs.pages.example.com` unchanged. The first preview waits for `*.docs.pages.example.com`. Every later PR reuses it. With 20 projects requiring previews and 10,000 previews, the ordinary layout needs 22 managed certificates plus custom domains. This addresses first-visit latency and issuance volume while keeping one production container. Certificate Transparency privacy is outside scope.

Design for a personal Porkbun installation with about 10 projects today, roughly 100 in prospect and fewer than 10 new projects in a typical week. These are sizing assumptions, never quotas. A cold restore or mass import can still hit CA limits. Bound concurrent orders, honor retry times and preserve working certificates.

## Current architecture and required changes

| Current code                                                                                                                                                    | Change                                                                                                                                        |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `infrastructure/_base.yml` and `prod.yml` put Caddy in front of Go. The production Caddyfile requests certificates on first access.                             | Publish only Forge Pages on TCP 80/443. Keep Caddy in development.                                                                            |
| `server/internal/server/server.go` serves plain HTTP and installs `GET /tls/ask` from `server/internal/tlsask`.                                                 | Add HTTP challenge and redirect handling, HTTPS, private diagnostics and a managed certificate lifecycle. Remove the ask handler and package. |
| `server/internal/deploy/service.go` calls `projects.Ensure`, optionally renames, creates and activates a deployment and publishes files inside one transaction. | Commit registration separately. Wait outside the transaction. Preserve atomic publication and per-repository serialization.                   |
| `domains.sql` and `projects.sql` select primary and serving domains using verification alone.                                                                   | Keep proof of ownership independent of TLS. Share an effective-primary decision across routing, API, CLI and CI.                              |
| `server/internal/server/backup.go` snapshots SQLite and deployments. Caddy holds keys on a separate volume.                                                     | Snapshot persistent CertMagic state under the server's data directory and accept old backups.                                                 |
| CLI and TUI display DNS verification and support rechecking it.                                                                                                 | Extend project and domain views with TLS. Add instance-admin status and retry with a local diagnostic path.                                   |

Develop the following stages in order, pairing each change with its tests. Keep the existing stack runnable until the listener, local-development and Compose changes can ship together. No public compatibility mode is needed.

## 1. Configuration and persistent intent

- [ ] Extend `server/internal/config/server.go` and its validation tests with [spec 5](docs/spec/05-configuration.md). Require HTTPS, ACME email, an explicit zone and both Porkbun keys in production. Validate zone boundaries, normalize DNS names and reject malformed input. Keep secret values out of validation errors. Add the HTTPS listener and isolated staging storage. Provide a development-only path for both local stacks.
- [ ] Add a migration after `0006_multiple_domains.sql` under `server/internal/store/migrations`. Persist the project preview-wildcard requirement independently of preview rows, pending cleanup independent of deleted rows, and enough state to retain a still-listed previous primary across a restart. Keep certificate bytes and keys out of SQLite.
- [ ] Seed the requirement once for existing active previews. Preserve names, deployments and claim proofs. Derive custom certificate requests from verified claims. Leave production-only projects, expired previews and unverified domains lazy. Never reset a true flag at startup.
- [ ] Add desired-inventory and cleanup queries under `server/internal/store/queries`. Use stable identifiers for stale work checks. Run `make sqlc` and check generated files. Derive live readiness from loaded material rather than trusting a stored success flag.

**Verify** fresh and upgraded databases, two successive restarts, registered projects without deployments, failed first previews, expired previews, staged versus production state and a public API host distinct from the base. Reject missing configuration without requiring a live Porkbun connection.

## 2. DNS and ACME integration

- [ ] Add CertMagic and the Porkbun libdns provider to the Go module. Test the selected versions against a fake Porkbun API before relying on name conversion, listing, mutation or TXT cleanup semantics. Keep provider code specific to Porkbun.
- [ ] Centralize permitted DNS operations. Generate names from the configured base and validated project name. Inspect exact records at both proposed names before binding. Reject incompatible records or unavailable lookups with an actionable message. Repeat the check if name selection changes before commit.
- [ ] For the first preview, create the project CNAME before the wildcard CNAME. Both point to the base. Confirm provisioning before creating challenge TXT records. Reconcile missing or incorrect A, AAAA and CNAME records automatically on managed names. Preserve operator records, parent-zone email, unrelated types and custom-domain DNS. A blocking unrelated type produces a diagnostic.
- [ ] Restrict name-and-type TXT deletion to the dedicated ACME owners in [§10.2](docs/spec/10-managed-tls.md#102-dns-authority). Serialize operations per challenge owner, including renewal and cleanup. Exercise timeouts, partial writes and restart recovery. Do not introduce a general record ownership database.
- [ ] Configure Let's Encrypt alone. Separate DNS-01 for wildcards from HTTP-01 for individual names. Verify solver selection, zone resolution for nested names, propagation checks and cleanup with a local ACME server such as Pebble and a test DNS responder. Disable request-triggered issuance and alternate issuers.

**Verify** exact provider calls for first registration, an already matching CNAME, conflict repair after registration, a parent apex claimed as a custom domain and a lookalike zone suffix. Assert zero writes outside allowed names and types. Simulate an interrupted challenge and overlapping requests for the same wildcard.

## 3. Certificate lifecycle and HTTPS

- [ ] Add a focused service under `server/internal` for inventory, readiness, waiting, retry and cleanup. Inject it into deployment, domain and serving services in `server.New`. Give tests a controllable clock and fake issuer. Keep the worker lifetime independent of any deployment request.
- [ ] Load usable keys from `<data_dir>/tls/` with restrictive permissions. Start challenge and diagnostic listeners before requesting certificates. Reconcile on startup, committed changes, periodic checks and administrator retries. Deduplicate orders and recheck intent after I/O. Use bounded application backoff and let CertMagic schedule renewals.
- [ ] Stop selecting removed or expired names immediately. Stop renewals and remove unused leaf material when safe, preserving shared accounts. Never revoke routinely. Persist failed cleanup before dropping the last ownership reference. Serialize cleanup with reuse of a name and discard stale tasks.
- [ ] Update `Server.Run`, `Serve` and shutdown paths. Use Go HTTPS with HTTP/2 and HTTP/1.1. Serve HTTP-01 before redirects. Preserve path and query for recognized hosts. Keep private diagnostics off the public router. Retire `tlsask`, its tests and references in the server command once local Caddy is independent.
- [ ] Add gzip and zstd negotiation around serving in `server/internal/serve`. Preserve `http.ServeContent` range, validator and HEAD behavior. Set appropriate cache variation and lengths, skip partial and pre-encoded bodies, and avoid double compression.
- [ ] Emit structured state changes and sanitized errors. Surface degraded coverage and failed renewals separately from liveness. Update the server command's current HTTP health probe so it cannot pass solely on a redirect or trigger issuance.

**Verify** with real client handshakes, negotiated protocols and decoded bodies. Include uncovered SNI, wildcard-covered unknown hosts returning 404, missing base certificate with working sites, expired certificates, process restart, provider outages, blocked renewals and graceful cancellation. Requests cannot enqueue orders or DNS writes.

## 4. Registration, deployment and deletion

- [ ] Split `deploy.Service.publish` into staging and validation, registration, a readiness wait and final activation. Keep `deploy/lock.go` semantics and repeat authorization, branch, project identity and name checks at commit. Never hold a SQLite write transaction over DNS, ACME or a wait.
- [ ] Register through `projects.Ensure` only after successful validation and conflict checks. Persist the preview requirement before provisioning. Wait up to five minutes for the required wildcard and routing records. Ready deployments take the fast path even with Porkbun down. No public loopback request is required.
- [ ] Keep activation, active pointer change and publication together. On failure discard staging, preserve the old deployment and return a useful error. A later successful order must never activate the failed upload. Allow retries against an empty registered project.
- [ ] Coordinate `server/internal/api/deployments.go`, `cli/internal/api/deploy.go` and `cli/deploy.go`. Allow upload time plus the wait. Show progress on stderr during the request, preserve JSON output and publish CI URLs and sticky comments only after activation. Cover client cancellation and an interrupted response.
- [ ] **Proposed rename handoff.** A production `name:` override can call `projects.Rename`. Preflight and reserve the candidate, prepare any required wildcard and records before switching, and recheck the reservation at commit. Keep the old binding on failure. After success release old names without redirects and clean up obsolete resources. A forge repo rename alone does not change hosts.
- [ ] Hook cleanup into `deploy.Service.DeleteProject`, also used by namespace deletion. Preview deletion and TTL collection must leave wildcard intent intact. Protect a recreated project against retries from a previous deletion.

**Verify** first production and preview uploads, unrelated writes while waiting, concurrent deployments and deletes, timeout followed by late success, rename failure, an upload retry and no per-PR increase in orders. Test startup migration with live previews and no CI rerun.

## 5. Custom domains and production URLs

- [ ] Extend `server/internal/domains/domains.go` to signal changed claims after commit, including rechecks, detachment and removal. Preserve existing DNS proof checks and grace periods. Start HTTP-01 after verification, independent of production publication.
- [ ] Review `GetPrimaryDomain`, `GetVerifiedDomain` and `ResolveProductionByDomain`. Keep verified claims exclusive even during TLS failure. Apply readiness separately when serving and selecting redirects. Use the same result in `ProductionURL`, `ProductionURLOf`, project responses and deployment output.
- [ ] Use only the first configured name as the intended primary, as described in [§4.3](docs/spec/04-routing-and-serving.md#43-custom-domains). Never promote an arbitrary alias. Retain the previous primary only while listed and ready during transition. Release omitted names immediately. Check claim identity after delayed issuance to prevent resurrection.

**Verify** first issuance pending, production continuing on the standard URL, reorder with and without a retained primary, expiry, recovery, detachment, removal and reassignment during provisioning. Test path and query preservation, 302 and no-store, standard host access and preview isolation.

## 6. API, CLI, TUI and local diagnostics

- [ ] Extend `libs/apitypes`, `server/internal/api` and `cli/internal/api` with the [status and retry contract](docs/spec/06-cli-and-api.md#certificate-operations). Report name, state, expiry, last safe failure and renewal trouble. Scope project details to repository readers. Enforce the human instance-admin guard for global inventory and retry.
- [ ] Add `git pages tls status [--json]` and `git pages tls retry [hostname]`. Reuse `cli/choices.go` and `resolveArgs`. Sort failed and pending choices first, require explicit input in noninteractive modes and never force reissuance. Extend `project show` and `domain status`.
- [ ] Update `cli/internal/tui` screens, keys, dialogs and help. Show production and preview coverage in Overview, DNS and TLS separately in Domains, and an admin-only TLS tab. Support details and retry from Domains and TLS with refreshed status.
- [ ] Add local read-only diagnostics in `server/cmd/forge-pages-server` and `infrastructure/fp-infra` for `./fp-infra tls status`. Query the running server over its private listener without launching another manager.

**Verify** CLI text and JSON, omitted arguments, picker cancellation, TUI navigation, authorization failures for non-admins including repo admins, unknown names, healthy retries, redacted errors and local inspection during API certificate loss.

## 7. Storage, packaging and rollout

- [ ] Extend `server/internal/server/backup.go` and `server/internal/sitestore` paths. Include durable account and certificate files, exclude temporary files and locks, and coordinate snapshots with key rotation. Verify restore checks, safe paths and restrictive modes. Preserve encrypted `fp-infra` archives including config and secrets. Restore old snapshots without stale keys leaking from a previous installation.
- [ ] Update `infrastructure/_base.yml`, `prod.yml`, `local.yml`, `server.example.yml`, `.env.example`, `versions.env` and `fp-infra`. Prompt for explicit zone, contact and secrets. Publish non-root HTTP and HTTPS listeners on TCP 80/443. Keep the server volume. Remove the production Caddyfile, service and UDP mapping. Keep Caddy image pins and local volumes scoped to development.
- [ ] Adapt `dev/Caddyfile`, `infrastructure/Caddyfile.local`, `compose-dev.yml` and `compose-server.yml`. Use local CA certificates and a loopback-only development entry point. Restrict issuance to local test hosts without the application ask endpoint. Test host-run and container-run servers with nested previews, no Porkbun credentials and no public ACME.
- [ ] Run `make test`, `make check-generated`, `make lint-go` and `pnpm format:check`. Exercise the local ACME suite in CI without external credentials. Run `make e2e` with its Forgejo prerequisites. Check both Compose variants, command help and generated man pages.
- [ ] Conduct a separate operator smoke test in a disposable Porkbun subtree using Let's Encrypt staging. Verify propagation, individual HTTP-01, nested previews, renewal and cleanup. Confirm staging keys and certificates cannot be selected in production. Keep live provider tests outside CI.
- [ ] Follow the [maintenance and rollback procedure](docs/guides/operator.md#first-upgrade-to-managed-tls). Verify backups before stopping Caddy. Retain old volumes, issue fresh certificates and check real URLs, status and logs. Review DNS changes separately on rollback. Remove planned-feature notices from guides only when the release ships.

## Scope limits

One active server, one DNS provider and one CA. No production proxy mode, custom Caddy image, ZeroSSL fallback, HTTP/3, external certificate uploads, imported Caddy certificates, metrics service or notification system. Keep existing hostname shapes, preview isolation, production-only custom domains and repository permissions.
