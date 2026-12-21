# 13. API contract and migration

The next pre-1.0 minor release changes collection responses in place under `/api/v1`. Ship server, CLI and TUI together. Upgrade third-party clients at the same time. No legacy array mode or parallel API version. The embedded applications use the same release contract.

## 13.1 Contract first

Follow [ADR-0015](../adr/0015-openapi.md). Define the authoritative schema in `openapi/forge-pages.yaml` with full paths, stable operation IDs, parameters, security alternatives, media types, error codes, response examples and nullable or optional fields. Cover the [management and CLI API](06-cli-and-api.md), machine endpoints, public metadata, health, browser login transactions, [viewer API](11-protection.md), uploads and streaming. Describe redirects where relevant. Exclude HTML and static assets. Keep the existing `error.code`, `error.message` and optional `error.hint` envelope. Preserve binary request bodies, headers, normal JSON and `application/x-ndjson` progress and terminal events.

Generate models and Go server interfaces and client with `oapi-codegen`. Retain handwritten domain validation, authorization, HTTP adapters and stream handling. Generate `paths` with `openapi-typescript` for `dfx-openapi` in both Angular applications. Commit outputs, pin tools and run `make generate` and `make check-generated`. Verify actual requests and responses including failure paths. Publish a static interactive reference and downloadable schema with the docs, outside the server binary.

## 13.2 Lists

Apply [ADR-0016](../adr/0016-pagination.md) to projects, deployments, previews including pending overrides, tokens, namespaces, members, accounts, invites, sessions and TLS certificates. Replace nested unbounded lists with paged operations and summaries. Leave naturally bounded collections such as configured forges and access modes alone.

```http
GET /api/v1/projects?page=2&page_size=25&sort=name&order=asc&q=blog
```

```json
{ "items": [], "page": 2, "page_size": 25, "total": 18 }
```

- One-based `page` defaults to 1. `page_size` defaults to 25 and ranges from 1 through 100. Reject invalid numbers, unsupported sort fields and unknown orders with 400. Allow `asc` and `desc`. Use an allowlist per endpoint and a unique stable tie-breaker. Default projects to ascending name, previews to ascending number and deployments to newest creation time then descending ID.
- Apply authorization and filters before counting and paging. Never disclose hidden resources through totals, empty slots, counts or eligibility messages. Search via `q`, a substring match that ignores case, Unicode included (SQL and in-memory lists fold the same way). Projects include forge, namespace and effective access filters. Reset page on filter change. Beyond the last page return an empty array with the actual total. Recover from deletion of a final row by moving to the last available page.
- Accounts, invites and namespaces are visible to admins or to every account, so the database filters, counts and slices them. Projects depend on a live forge permission per repository, discovered repositories on provider responses and TLS certificates on in-memory provider state. Members carry live verification, and deployments, previews, tokens, sessions and impact previews are small sets bounded by retention, expiry or one owner. The server authorizes and assembles these per request, then filters, counts and slices them in memory. Only the requested project page is rendered in full. Totals count authorized matches in both cases. Search matches text fields such as names, paths, states and decimal IDs, not timestamps.
- Discovery reuses each identity's provider results for 20 seconds, keyed by caller, identity and credential. Search, filters, sort and paging apply to that cached list, so they never fetch from the forge again, and concurrent requests share one fetch in progress. It follows up to 500 provider pages per identity. Eligibility is worked out for the returned page only, unless `eligible=true` filters on it, and whether a disabled namespace can be enabled is cached like the provider results. An identity that fails, or reaches that limit, appears in `failures` while the other identities' results remain listed.
- CLI list commands follow pages automatically, including `--json`. Explicit `--page` or `--page-size` requests a single page. Map `--search`, `--sort` and `--order` to server parameters. Handle page failures explicitly. Apply the same traversal to internal pickers and lookups. The TUI fetches only the current page with `[` and `]`, preserves selection where possible and shows range and total. Web encodes list state in the URL.
- For third-party clients replace iteration over the response itself with iteration over `response.items`. With the example above page 1 already contains all matches. Stop when `page * page_size >= total` or no rows remain. Results can move between requests. Refresh on changes.

## 13.3 Management operations

Paths below are relative to `/api/v1`. Apply the [authentication rules](08-security.md) and [account model](02-accounts-and-permissions.md). Retain existing operations unless explicitly changed.

| Operation                                                                                   | Contract                                                                                                                                                                                                          |
| ------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /server`                                                                               | Include dashboard availability and managed TLS support alongside version, public URL and claim state.                                                                                                             |
| `POST /auth/browser`                                                                        | Start login or authenticated linking with forge, intent, optional invite and safe return route. Return an authorization URL. Resolve the existing forge callback by bound flow.                                   |
| `GET /auth/session` · `POST /auth/logout`                                                   | Return browser session context and CSRF value without a reusable credential. Logout revokes the current login.                                                                                                    |
| `GET /me/sessions` · `DELETE /me/sessions/{id}` · `DELETE /me/sessions?except_current=true` | List and revoke own sessions. Include opaque identifier, current marker, client label, creation, last use and expiry. Omit IP addresses by default.                                                               |
| `GET /users/{id}/impact` · `DELETE /users/{id}/sessions`                                    | Admin removal preview and revoke-all for another account. No per-session disclosure.                                                                                                                              |
| `GET /repositories` · `POST /projects`                                                      | Discover visible repositories, then register with `repo` and optional `name`, `production_branch`, `production_access` and `preview_access`.                                                                      |
| `GET /projects/{p}/deployments/{id}`                                                        | Authorized detail scoped to the project, independent of list pagination.                                                                                                                                          |
| `GET /memberships?namespace={host/path}`                                                    | Paged identity membership with verification state. Each row's `capabilities.remove` says whether the caller may remove that member (server admins). Encode the full host and nested path as a single query value. |
| `GET /namespace-impact?namespace={host/path}`                                               | Authorized consequences of disablement and optional deletion, including subgroups. Page affected resources.                                                                                                       |
| `POST /invites`                                                                             | Return the single-use code once. Derive the link from the public URL only when the dashboard is enabled.                                                                                                          |

Expose server-calculated action booleans in `capabilities` on applicable resources, for example `update`, `delete`, `rollback`, `manage_tokens` and `manage_access`. Respect scope, role, repository permission and resource state. Never trust a client-supplied capability. Return safe impact counts and only authorized details. Recompute at execution. Distinguish partial deletion from complete success.

Use on-demand paged discovery for GitHub, GitLab and Forgejo/Gitea. Search across linked identities, deduplicate by forge and immutable repository ID and scope short-lived caches to the caller, identities and credentials. No background mirror. Report partial provider failures and allow manual entry. Where a forge cannot supply exact totals, use an opaque `next_cursor` with optional total and next/previous navigation. Do not invent counts. Recheck live eligibility at registration.

Expose session list, individual revoke and revoke-others in CLI and TUI alongside admin revoke-all and removal preview. For browser requests, keep the CSRF field out of persisted client state. Preserve CLI login responses and never return browser session credentials in JSON. Preserve one-time credentials only in creation responses. Use the same error codes for equivalent operations across all clients.
