# Web management implementation plan

**Status — implementation in progress.** The baseline is 0.5.0. The viewer already ships. The checkboxes track verification for the coordinated migration. Use the [specification index](docs/spec/README.md) for target behavior. Check off work only after running the corresponding checks. Each milestone includes tests and hands a working increment to the next. Commands for new targets apply once introduced.

Ship the ten milestones in one coordinated minor release. Keep dashboard access off by default until the release checks pass. Preserve viewer login, CLI OAuth and CI uploads throughout. Never ship an intermediate server with incompatible released clients. No compatibility mode for array responses.

## 1. Establish the contract and generation pipeline

**Input** — [API contract](docs/spec/13-api-contract.md), [CLI and API](docs/spec/06-cli-and-api.md), [ADR-0015](docs/adr/0015-openapi.md). Start from current wire behavior before migrating collections.

- [x] Inventory `server/internal/api`, `server/internal/viewer`, `libs/apitypes` and `cli/internal/api`. Map operations to handlers, Go callers and Angular consumers. Include errors, authentication, health, viewer transactions, callbacks, multipart or binary bodies as actually served and deployment progress streams.
- [x] Create `openapi/forge-pages.yaml` and pinned generator configs. Generate Go wire types, server interfaces and client with `oapi-codegen` and TypeScript paths with `openapi-typescript`. Commit generated files. Keep adapters for domain conversion, permissions, streaming and CLI errors. Remove redundant handwritten definitions as callers migrate.
- [x] Extend `Makefile`, Go tools, pnpm scripts and `.github/workflows/ci.yml`. Regenerate in a clean tree and fail on changed or missing outputs. Preserve sqlc and man checks. Add operation coverage, schema examples and real handler/client round-trip tests, including non-2xx and NDJSON terminal errors.
- [x] Verify `make generate && make check-generated` and `go test ./libs/... ./cli/... ./server/internal/api/...`. Intentionally change a schema locally to prove stale output fails, then restore and regenerate.

**Exit** — Repeated generation is deterministic. Current clients pass through generated contracts. No database changes. Milestone 2 can change all list shapes together.

## 2. Migrate collections and permission reporting

**After 1** — [ADR-0016](docs/adr/0016-pagination.md), [pagination](docs/spec/13-api-contract.md#132-lists), [permissions](docs/spec/02-accounts-and-permissions.md).

- [x] Replace unbounded arrays and nested lists with typed pages in the schema. Define endpoint-specific sort keys and filters. Include pending preview overrides, members and TLS. Add capability objects derived from `server/internal/perms` and human authorization rules.
- [x] Update `server/internal/store/queries`, sqlc output and API handlers. Apply visibility before slicing and totals, including live forge checks. Add indexed migrations only where query plans warrant them. Test duplicate sort values, empty pages, invalid bounds, partial access, permission changes and private resource concealment.
- [x] Update `cli/internal/api`, commands, pickers and JSON output together. Traverse every page by default, support explicit page and search/sort flags, and surface later-page failures. Remove all legacy collection decoders.
- [x] Update `cli/internal/tui` model, bindings, help and screens. Fetch one page, reset after filters, preserve selection and recover after deleting the last row. Test CLI results above 100 rows and TUI page transitions with mock request assertions.
- [x] Run `make generate && make check-generated && make test`. Compare CLI aggregate IDs with the union of individual pages for the same account.

**Exit** — No unauthorized rows or counts. Every existing list consumer works against only the new format. Reuse paging and capability helpers for new endpoints in 3, 6 and 9.

## 3. Add browser authentication and independent sessions

**After 2** — [ADR-0014](docs/adr/0014-management-authentication.md), [security](docs/spec/08-security.md), [configuration](docs/spec/05-configuration.md).

- [x] Add `web.enabled` to `server/internal/config` and metadata. Extend session storage through `server/internal/store/migrations` and queries for client labels and browser flow bindings as needed. Preserve existing token hashes, expiry and CLI sessions. Verify new and upgraded databases, restart and cleanup.
- [x] Extend `server/internal/accounts`, `auth` and `api`. Implement browser start, callback dispatch, CSRF context, logout, session list/revocation, admin revoke-all and corresponding schema. Scope cookie emission narrowly. Enforce explicit header precedence, exact origin, flow binding and independent bearer-only operations.
- [x] Implement CLI and TUI session commands, current marker, timestamps and revoke-others confirmation. Keep labels private and avoid IP collection. Check last-session forge token cleanup. Test disabled dashboard behavior and enabled/disabled transitions.
- [x] Cover sibling-origin requests, forged or missing CSRF, stale state, wrong forge, callback replay, concurrent bootstrap, identity linking, invalid bearer with valid cookie, CLI and viewer isolation, session expiry and independent revocation. Run `make generate && make test`.

**Exit** — Separate browser and CLI sessions share one TTL. Each can be revoked while the other continues. Disabling management leaves viewer and CLI behavior intact. Milestone 5 can use the browser flow.

## 4. Split the workspace and migrate viewer authentication

**After 3** — [ADR-0017](docs/adr/0017-frontend-architecture.md), [ADR-0018](docs/adr/0018-browser-testing.md), [viewer protection](docs/spec/11-protection.md).

- [x] Move `web/src` into the [workspace layout](docs/spec/12-web-management.md#126-engineering-and-verification). Set Lyra in `web/components.json`, migrate existing Vega components, adopt Spartan/SimUI compositions, Tailwind and `dfx-theme`. Preserve logo and viewer system theme. Add typed `dfx-openapi` clients and isolated query providers. Remove handwritten viewer wire types.
- [x] Configure `web/angular.json`, proxy files, separate output roots, `server/internal/viewerui` and a management embed package. Update `make web`, `web-dev`, `web-dev-viewer`, `test-web`, clean targets, container builds and `.goreleaser.yaml`. Verify route allowlists, CSP, asset integrity, cache behavior and missing-bundle diagnostics.
- [x] Add `make e2e-web` with Playwright, embedded builds and fakeforge. Add test-only clock, policy, account and DNS controls outside production builds. Preserve host and port mapping for custom domains. Check SRI, CSP, focus, invalid input state, unexpected console output and exceptions.
- [x] Port `TestBrowserPassword` including wrong/correct passwords, original paths, reload, seven-day expiry, live policy change, expired transaction and site logout. Port `TestBrowserPrivate` including lost transactions, custom domains, OAuth, sibling SSO, denial privacy, account switching, policy logout and global logout.
- [x] Compare assertions against `server/internal/server/browser_test.go`. Run `make web && BROWSER_REQUIRE=1 make test && make test-web && make e2e-web` before removal. Once parity passes, remove the Go browser tests, `dev/cdp` and obsolete CI flags. Require Playwright in CI and rerun all suites. Keep non-browser Go coverage.

**Exit** — Both bundles embed independently. Viewer workflows pass with Playwright alone. No test control is reachable in production. Management can build on the shared shell primitives.

## 5. Deliver browser entry, navigation and onboarding

**After 4** — [ADR-0013](docs/adr/0013-management-dashboard.md), [entry and navigation](docs/spec/12-web-management.md#121-entry-and-authentication), [routing](docs/spec/04-routing-and-serving.md).

- [x] In `server/internal/api` and `server/internal/server` reserve API, assets, callbacks and viewer routes. Implement root, deep links, disabled text landing and 404s. Scope fallback to the public host. Test collisions and custom domains.
- [x] Build `web/projects/management` core auth, route guards, account-scoped queries, sidebar, mobile drawer, breadcrumbs, palette, Help, About, theme and accessible dialogs. Keep version, description and copyable CLI login available before and after authentication.
- [x] Implement first-admin setup, forge selection, login return, invitation fragment removal, manual entry, linking, expiry and logout. Clear caches on account changes. Add role-sensitive empty states, recovery links and one-admin warning. No additional storage migration.
- [x] Run `make test-web && make e2e-web` with concurrent bootstrap, malformed invites, deep links, disabled management, keyboard-only navigation, mobile and theme persistence. Check browser history for secrets.

**Exit** — A person can join without a terminal, open an authorized deep link and leave without leaking cached data. Project features can use the authenticated shell.

## 6. Discover repositories and register projects in both clients

**After 5** — [registration](docs/spec/12-web-management.md#123-registration-and-projects), [API operations](docs/spec/13-api-contract.md#133-management-operations), [namespace membership](docs/adr/0009-namespace-membership.md).

- [x] Extend `server/internal/forge` adapters, `repoaccess`, fakeforge and the contract with paged discovery, scoped short-lived caching, safe eligibility and provider continuation. No repository mirror. Test duplicate identities, partial outages, nested groups, hidden repositories, transfers and stale permissions.
- [x] Add dashboard and TUI search, filters, manual entry and explicit inline enablement. Share the existing registration endpoint, name and branch defaults, hostname preview, access editor and one-time credential dialog. Handle both generated passwords and conflicts without losing unrelated input.
- [x] Add empty-project guidance, forge-specific CI snippets and contextual setup links. Test a new project with zero deployments, disabled namespace, non-admin denial, manual fallback and a first upload from the existing CLI.
- [x] Run `make generate && make test && make test-web && make e2e-web`.

**Exit** — The same account can register in either client. A real upload activates the registered project without a dashboard upload endpoint. Milestone 7 can use these fixtures.

## 7. Implement operational project screens

**After 6** — [project sections](docs/spec/12-web-management.md#123-registration-and-projects), [deployments](docs/spec/03-deployments.md), [TLS](docs/spec/10-managed-tls.md).

- [x] Add authorized deployment detail to the schema and Go handlers. Reuse existing storage. Build `features/projects` list, overview, settings, deployments, previews, domains and deep links. Implement URL filters, sorting, page recovery and mobile controls.
- [x] Add branch changes, current/target rollback comparison, preview deletion, typed project deletion, DNS record copying, recheck and authorized TLS retry. Keep domains repository-owned. Use query invalidation, focus refresh, targeted visible-tab polling and manual refresh.
- [x] Test rollback authorization, inactive projects, external deployments, expiry, partial DNS failure and stale permissions. Run `make generate && make test && make test-web && make e2e-web`.

**Exit** — A project can be managed from registration through rollback and deletion. The application reports server state accurately and never implies build status.

## 8. Complete protection and token management

**After 7** — [sensitive actions](docs/spec/12-web-management.md#124-protection-and-sensitive-actions), [access](docs/adr/0011-environment-access.md), [scopes](docs/adr/0012-project-token-scopes.md).

- [x] Reuse the registration editor in settings and previews. Display effective policy, source, pending expiry, impacted environments and public exposure warnings. Confirm sensitive changes, validate manual passwords and support generation and rotation.
- [x] Deliver read/deploy scope matrix, expiry, PR binding, replacement and explicit revoke. Use existing token and policy storage. Check API response redaction and capability enforcement. Keep secret input and output out of retained mutation data, snapshots and traces.
- [x] Verify inheritance, two generated passwords, rotation ending viewer access, unaffected automation reads, pending PR expiry and replacement without pipeline interruption. Run `make test && make test-web && make e2e-web`.

**Exit** — Management never retrieves a prior secret. Lost responses have an explicit recovery path. Reuse the secret dialog for invites.

## 9. Complete namespace, personal and admin workflows

**After 8** — [administration](docs/spec/12-web-management.md#125-namespaces-and-administration), [accounts](docs/spec/02-accounts-and-permissions.md), [ADR-0008](docs/adr/0008-first-login-becomes-admin.md).

- [x] Add read-only impact queries to `server/internal/accounts`, `namespaces` and `api`. Page affected resources and redact unauthorized details. Recheck consequences on execution. Expose account removal preview across CLI, TUI and dashboard. Test partial cascade failures and recovery.
- [x] Build namespace overview, projects, members, identity choice, enable/join/leave/remove, disable and separate cascading deletion. Cover personal namespaces, subgroups, orphaned groups and ownership changes.
- [x] Build profile, identities and session management. Implement account roles, rename, revoke-all, typed removal, invite lifecycle and managed TLS inventory, details and retry. Omit browser links when disabled. Show contextual warnings and last-admin/identity protections.
- [x] Run `make generate && make check-generated && make test && make test-web && make e2e-web` with member, writer, project admin and instance admin fixtures. Verify project tokens are revoked on account removal.

**Exit** — All authorized TUI operations have a usable browser equivalent. No operator secrets are exposed. A permission change during editing is handled safely.

## 10. Verify parity and prepare the coordinated release

**After 9** — [browser testing](docs/adr/0018-browser-testing.md), [operator upgrade](docs/guides/operator.md#dashboard-upgrade), [release contract](docs/spec/13-api-contract.md).

- [x] Expand `server/internal/devseed` and `dev/fakeforge` fixtures as needed throughout milestones 4–9. Verify multi-forge, empty and large lists, pending previews, expiring sessions, membership warnings, access variants and TLS failures. Check each management action against the TUI and document evidence for any gap before release.
- [ ] Require Playwright journeys in CI against embedded builds, including disabled mode, account changes and viewer isolation. Add axe checks, manual keyboard and screen-reader review, reduced motion and selective desktop/mobile light/dark screenshots. Review all WCAG 2.2 AA failures. The manual review is still open. It doesn't hold back the enabled default (decided 2026-12-22).
- [x] Publish the interactive OpenAPI reference and downloadable schema through `dev/render-docs.sh` and the docs workflow. Update shipped guides, examples, `web/README.md`, upgrade instructions and Changesets release notes. Include a third-party list migration example and coordinated upgrade warning.
- [x] After parity passes set the release default to enabled. Verify explicit disablement, both embedded bundles, container and GoReleaser artifacts, missing-asset diagnostics and absence of fixture controls. Rehearse a 0.5.0 database upgrade and backup restore.
- [x] Run `make generate && make check-generated && make lint && make test && make test-web && make e2e-web && make build`. Start the Forgejo dependencies with `make dev-deps-forgejo` and run `E2E_REQUIRE=1 make e2e`. Render the documentation to a temporary directory and verify routes and links.

**Exit** — A clean install, upgrade and disabled installation all pass. Publish matching CLI and server artifacts together through the normal release process. Keep this checklist accurate as work lands.
