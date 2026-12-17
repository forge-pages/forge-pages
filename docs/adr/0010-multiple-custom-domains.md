# A project has several custom domains: the first is primary, the rest redirect to it

`domains:` in the repo config lists a project's custom domains, for example `[project.com, www.project.com, project.dev]`. The **first entry is the primary** (canonical) domain. When the primary is ready, every other ready domain answers with a `302` to the same path and query on the primary, so a site keeps one origin for search engines, cookies and storage. `domain: x` stays as shorthand for `domains: [x]`.

Each domain is its own **claim**, with its own TXT challenge, DNS check, failure clock and detachment ([spec 4.3](../spec/04-routing-and-serving.md#43-custom-domains)). Domains of one project often live in different zones (`project.dev` next to `project.com`), so one proof can't cover them. A production deploy reconciles the stored claims with the list: listed domains keep their claim and TXT value, new ones get a claim, and unlisted ones are released. Reordering changes the configured primary without changing proof of ownership. A domain that can't be claimed (verified by another project, under the base domain, past `domains.max_per_project`) gets a warning; the others still apply.

Each verified claim gets its own certificate asynchronously. Only verified domains with usable TLS can serve or receive redirects. The first configured domain becomes the reported production URL once ready. During a change, retain a still-listed, ready previous primary until the replacement is ready. Removing a name releases it immediately. With no eligible primary, report the standard project URL and serve other ready aliases directly. Expiry of the active primary also returns the reported URL to the standard host until recovery.

The standard project host always serves production. Previews never use custom domains. See [routing](../spec/04-routing-and-serving.md#43-custom-domains).

## Considered Options

- **`domain:` plus a separate `aliases:` list**: rejected. Two keys for one concept; a list with "first wins" says the same thing.
- **Per-entry objects (`host:`, `redirect:`)**: rejected for now. No use case needs an alias that serves instead of redirecting; the shape can still grow into objects later.
- **Aliases serve the same site**: rejected. Duplicate origins split cookies and storage, and search engines see duplicate content.
- **One TXT challenge per project, reused under every domain**: rejected. Domains are verified, detached and released one by one, so each needs its own claim; a shared value would also have to rotate for all domains whenever one is claimed again.
- **Automatic `www` ↔ apex pairing**: rejected. It would claim a host the user didn't list. Listing `www.` explicitly costs one line.
- **Keep the single `domain` field in the API next to `domains`**: rejected. Forge Pages is pre-1.0, and the CLI and server are released together.

## Consequences

- The schema allows several claims per project (`UNIQUE (project_id, domain)`). Each claim stores its index as `position`. Position 0 identifies the configured primary, independently of the active redirect target. A list whose first domain couldn't be claimed, or whose primary was detached, has no primary until the next production deploy. "First project to verify a domain owns it" still holds per domain.
- `domains.max_per_project` (`server.yml`, default 5) limits certificate issuance and domain squatting per project.
- Every listed domain needs its own TXT record and routing record, including those that only redirect.
- The redirect is temporary and carries `Cache-Control: no-store` so clients follow changes to the primary without a cached redirect loop. It runs before the repo's own redirect rules and applies to production only. Previews still use the base domain.
- The API returns `domains: [...]` (each with `primary`) instead of `domain`; `git pages domain recheck <project> [domain]` checks one or all.
