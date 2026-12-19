# Production and preview protection implementation plan

**Status — implemented, live provider verification pending.** Ship the nine phases together. The checkboxes track implementation and verification. Current deployments remain public.

[Protection specification](docs/spec/11-protection.md) · [Environment access decision](docs/adr/0011-environment-access.md) · [Token decision](docs/adr/0012-project-token-scopes.md) · [Operator upgrade](docs/guides/operator.md#protection-upgrade)

## Release outcome

An admin can publish a public site with private previews, a writer can share one PR using a password, and a test job can read only that PR. A visitor never needs a management account. Existing sites and credentials keep their behavior on upgrade without manual server configuration. The CLI removes `--allow-production`.

Keep the main server artifact self-contained. No dashboard, SSR, generic identity providers, login-only mode, operator mode restrictions, custom branding or persistent audit database.

## 1. Domain model, configuration and storage

- [x] Define modes, policy sources, effective access, scopes and PR restrictions in shared types. Distinguish an absent override from explicit public access. Keep secret input separate from read models.
- [x] Implement [server defaults and limits](docs/spec/05-configuration.md#planned-viewer-settings) in `server/internal/config`. Validate config and environment overrides. Reject protection in repo config.
- [x] Add SQLite migrations and queries under `server/internal/store`. Model project and per-PR overrides, password hashes, revisions, pending expiry, token scopes, viewer sessions, encrypted credentials, login transactions and one-time codes. Index expiry and owner lookups. Define cleanup for predeployment state without creating a live deployment.
- [x] Test fresh install, upgrade and restart with real prior-schema fixtures. Verify both production and previews inherit public on unchanged config. Run generation and check generated files.

**Exit check** — Existing deployments and URLs are unchanged. Table-driven tests cover every inheritance source, including explicit public below private and independent production settings.

## 2. Project tokens

Depends on phase 1. Complete the credential migration and its enforcement together.

- [x] Evolve `server/internal/deploytokens`, auth, store queries and API types into one project token lifecycle. Preserve secret hashes, IDs, creator, timestamps, descriptions, expiry, owner verification and predeployment use. Migrate preview deployment for every token and production deployment only for the old enabled flag. Grant no reads.
- [x] Authorize each operation with [the four scopes](docs/spec/11-protection.md#115-project-tokens). Check project, current owner, expiry, revocation and optional PR before allowing read, upload or preview deletion. Keep CI identity authorization independent.
- [x] Reject legacy production input, invalid PR bindings and unknown or contradictory grants. Preserve omitted-scope defaults. Revoke PR-bound tokens at removal, expiry or pending cleanup, and all affected tokens at project or creator deletion.

**Exit check** — Exercise all scope combinations against both environments, neighboring PRs and unrelated repositories. Verify rename, transfer, missing creator access, expiry, revocation and old secrets. A deploy-only credential cannot view a protected asset.

## 3. Policy management

Depends on phases 1–2.

- [x] Add authenticated project registration and policy mutations to projects and API. Reuse management authorization. Test read, write, admin and server admin, plus rejection of CI and project credentials.
- [x] Resolve live policies independently of deployment snapshots. Bind PR overrides to the preview lifecycle. Coordinate registration, deployment publication, rollback, deletion and TTL cleanup. Make policy changes and grant invalidation atomic.
- [x] Implement Argon2id storage with parameterized hashes, unique salts and bounded work. Bundle a licensed English word list, document provenance and list size, and sample three words uniformly with secure randomness. Test minimum length, rotation, inheritance and safe output.

**Exit check** — Configure protection before first publication. Race uploads with policy edits and deletion. Confirm no unprotected first response, no restored password after mode changes, and no leftover PR access after reopening.

## 4. Viewer authentication and sessions

Depends on phase 3. Keep integration routes unavailable to production traffic until enforcement and UI are complete.

- [x] Implement central viewer transactions, password verification and throttling. Bound input, concurrency and counter growth. Use controlled clocks to test cooldown, shared-policy limits, cross-project IP limits and recovery.
- [x] Reuse forge OAuth apps and callback dispatch. Separate CLI and viewer state, PKCE, account switching and expiry. Encrypt credentials with existing infrastructure. Keep viewer login outside first-admin, invites and linking.
- [x] Implement host-bound one-time redemption, server-side session checks, policy logout and global viewer logout. Bind state to browser and destination, validate return paths, redact logs and garbage-collect expired credentials. Cover custom domains without parent-domain cookies.

**Exit check** — Test replay, concurrent redemption, tampering, login CSRF, open redirects, sibling hosts, reassigned domains, restart, password rotation and logout across hosts. Verify viewer login on an unclaimed instance leaves it unclaimed.

## 5. Forge authorization

Depends on the shared model and viewer identity from phases 1 and 4.

- [x] Extend repository permission resolution in `server/internal/forge` with `ExplicitRead`. Keep viewer evidence separate from the management cache in `perms`. Keep ordinary permission and anonymous lookup behavior intact. Scope cached evidence to forge, immutable repo and identity. Preserve management aggregation without pooling viewer identities.
- [ ] Verify actual provider responses and OAuth scopes for GitHub/GHES, GitLab and Forgejo/Gitea. Establish a provider test matrix for owner, direct collaborator, inherited read, write, admin, unrelated public/internal reader and revoked membership. Record any unsupported evidence before release. Never infer membership from visibility.
- [x] Distinguish denial, invalid OAuth credentials and unavailable verification. Cache verified access for at most 60 seconds. Never extend on errors.

**Exit check** — All provider fixtures demonstrate explicit read for collaborators and denial for visibility alone. A permission loss takes effect within 60 seconds. A forge outage after expiry produces 503. Existing management tests still pass.

## 6. HTTP serving

Depends on phases 2–5.

- [x] Insert the check in `server/internal/serve` after host resolution and before site handling. Route server-owned callbacks and logout separately. Keep health, ACME and management routing intact.
- [x] Cover every production hostname, alias transitions and PR hosts. Enforce [response behavior](docs/spec/11-protection.md#116-serving-and-abuse-controls) for navigations, assets, HEAD, ranges, conditional requests, redirects, SPA and errors. Prevent repo header overrides. Handle bearer requests independently of cookies.
- [x] Add structured, redacted events for authentication, throttling, token and policy mutations.

**Exit check** — Exercise hostile uploaded headers, redirects and error pages, direct asset URLs, invalid bearer with valid cookie, cache validators and host changes. No protected bytes leak. Public response behavior stays unchanged except for reserved routes where applicable.

## 7. Viewer SPA and packaging

Depends on the phase 4–6 browser and API contracts.

- [x] Create `web/` with Angular CLI in a pnpm workspace using the shared lockfile. Use standalone components, client routing, Spartan NG and Tailwind CSS. Implement password entry, forge confirmation, account switching, denial, retry, throttling and logout. Use forge-pages branding and automatic light/dark mode.
- [x] Provide `pnpm --filter web start` with a Go API proxy. Serve production assets from `go:embed` and isolate SPA fallback from API, OAuth and deployed sites. Keep secrets out of browser storage and telemetry.
- [x] Build assets before Go compilation in local builds, tests, Docker, CI and GoReleaser. Verify clean checkout builds and the final binary without Node or external asset hosting.

**Exit check** — Test keyboard navigation, focus, error announcements, mobile layouts, both themes, deep links, expired codes and cross-domain return in a real browser against the embedded build.

## 8. CLI, TUI and CI

Depends on phases 2–3 and 6.

- [x] Implement [command and API changes](docs/spec/06-cli-and-api.md#planned-access-management) and TUI parity. Show configured and effective modes, source and public exposure warnings in human and JSON output. Test hidden confirmation, stdin, generated output, conflicting flags and cancellation.
- [x] Replace the production flag with repeatable scopes and optional PR binding. Update help, man pages, examples, CI wrappers and completion tests. Preserve token prefix, environment variable and quiet mode.
- [x] Return effective access from deployments and refresh sticky comments on each deploy. Keep URLs free of credentials. Test all three modes without disclosing repository metadata on login screens.

**Exit check** — Follow the [sharing and automation examples](docs/guides/protection.md) through CLI and TUI. Check emitted JSON, logs and comments for secrets. Old flag use fails clearly.

## 9. Release verification and migration

Depends on every previous phase. Ship one coordinated release.

- [x] Run `make test`, `make check-generated`, `make lint-go`, `pnpm format:check`, frontend tests and production build, and `make e2e` with Forgejo prerequisites. Add browser coverage for password sharing, OAuth SSO, custom domains, session expiry and logout. Recheck CLI OAuth device and browser flows.
- [x] Rehearse upgrade from the previous release with public and private repositories, live previews and both legacy token variants. Verify no config change, no extra callback registration, no new read grants and no secret reissue. Exercise fresh registration before upload.
- [x] Check scanner and browser behavior against public-to-protected transitions. Document limitations of old caches and service workers. Verify enforcement after restart, password rotation, policy changes, deletion and permission revocation.
- [x] Update release notes, guides and examples together. Remove planned notices only when shipped. Explain flag removal, scope migration, three-word passphrase limits, writer authority and independent token revocation.
- [x] Rehearse rollback using a verified pre-upgrade backup of database, configuration and deployments. Keep traffic blocked during rollback. The previous binary serves sites publicly. Restore traffic only after removing protected content or providing equivalent external protection. Reconcile credentials revoked since the backup.

## Verification record

- Local checks passed for the race-enabled Go suites, embedded Chrome flows, CLI integration, Angular unit tests, production bundle, generated files, lint and formatting. The Docker image included the viewer UI. The end-to-end stack used Caddy, the fake forge and local Forgejo.
- A loopback-only rehearsal used builds from the pre-change checkout and the implementation. It deployed production and PR 42 for public and private fake repositories, created both legacy token variants, and verified backup contents. The upgrade preserved the four responses. Neither legacy credential granted protected reads. Protection survived restart. Restoring the previous data, configuration and binary reproduced the original site responses.
- The [provider checklist](docs/guides/forges.md#viewer-sign-in-unreleased) still requires live identity and membership tests. The browser OAuth flow used the fake forge. Local Forgejo deployment tests do not establish viewer membership behavior on hosted instances.

**Release gate** — All acceptance checks pass, provider evidence is verified, and the upgrade and rollback procedures have been exercised. Never deploy a partial implementation that accepts a policy without enforcing it.
