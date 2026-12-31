# 11. Production and preview protection

**Unreleased.** Earlier releases serve deployments publicly even for private repositories.

## 11.1 Who can visit

| Mode       | Browser access                                                                                         |
| ---------- | ------------------------------------------------------------------------------------------------------ |
| `public`   | Anyone                                                                                                 |
| `password` | Anyone who proves knowledge of the policy's shared password                                            |
| `private`  | A viewer who signs in on the repository's own configured forge and has explicit repository read access |

A scoped [project token](#115-project-tokens) also allows automated reads. There is no login-only mode, generic identity provider or viewer allowlist. Viewers need neither an invite nor a forge-pages account. Viewing never creates, links or bootstraps an account. Even the first viewer on an unclaimed server gets no management privileges. Server admins follow the same viewer rules.

Resolve the policy for the requested environment on every request. Production uses one policy across its standard hostname, all custom domains and retained primary domains. Previews never inherit production settings.

| Target     | Resolution order, first configured value wins                    |
| ---------- | ---------------------------------------------------------------- |
| Production | Project production → server production default                   |
| Preview    | Individual PR → project preview default → server preview default |

Both server defaults start at `public`. Operators can independently default either to `private`. Defaults impose no restrictions on overrides. An omitted override or `inherit` follows its parent dynamically. A change takes effect when the new settings become active, including for existing deployments. Repository visibility changes never change access. Warn managers about public content from private repositories.

## 11.2 Managing access

Only human management sessions may change policies. Use existing forge-derived project permissions, including the server admin override.

| Action                                                                                     | Minimum permission |
| ------------------------------------------------------------------------------------------ | ------------------ |
| Inspect modes, inheritance and effective policy                                            | Read               |
| Set, reset or rotate access for one PR, including making it public                         | Write              |
| Browse and download the files of any retained deployment                                   | Write              |
| Configure production or the preview default, rotate their passwords, manage project tokens | Admin              |

Store policies separately from deployments. Reject access keys in `forge-pages.yml`. CI identities, project tokens, redeploys and rollbacks cannot edit policies. Allow admins to register a project with policies before upload. Allow writers to configure a PR before publication. Serialize configuration and activation so a committed policy applies from the first served byte. A pending policy alone publishes nothing.

Policies govern visitors of a site. [Browsing a deployment's files](../adr/0020-deployment-files.md) in management ignores them, so writers and server admins can read a protected environment without its password or a viewer session. Read permission isn't enough, because on a public repository every account on the forge has it.

A pending PR expires after the configured preview TTL (default 14 days). First deployment starts normal preview retention. Updates preserve overrides. Explicit deletion and expiry remove the override, grants and PR-bound tokens, including pending ones. A reopened PR starts with inheritance. Delete all associated state on project deletion. Bind state to immutable project and environment identities so reusing a hostname or PR number cannot resurrect grants.

Each password policy owns one salted Argon2id hash. Require at least eight characters with no composition rules. Generate exactly three independently sampled lowercase English words joined by hyphens using a cryptographic random source and a large bundled list. Use words of at least two letters. Show generated secrets once. Never expose a stored password or hash. Replace the hash and revoke affected grants atomically on rotation. Discard the hash on switching modes or resetting inheritance. Entering password mode needs a fresh password.

A shared preview password unlocks all previews inheriting that policy. An override has its own grants even if the password text matches. Reevaluate the policy source and revision before accepting a grant. Changes invalidate affected authorizations immediately, including inherited ones, without logging out unrelated viewers or discarding a still-valid central forge login.

## 11.3 Forge authorization

Use one repository access result with the existing `Permission` level and independent `ExplicitRead` evidence. Management continues to use ordinary permissions. For viewers, check only the selected OAuth identity on the project's forge against the immutable repository ID. Never combine unrelated viewer identities or reuse a management admin override.

Ownership, direct collaboration and inherited team or group access count when they confer repository read or higher. Public or internal visibility alone never qualifies. GitLab's project and group grants must be evaluated before its visibility fallback. GitHub and Forgejo/Gitea `pull` alone is insufficient. Reuse verified evidence and request additional forge data only when needed. A successful ordinary lookup must not masquerade as confirmed membership.

Cache verified results for at most 60 seconds per forge, repository and identity. Changing access on the forge must affect subsequent requests within this window. A definitive denial gives 403. If verification is unavailable after expiry, return 503 with retry, never stale authorization. Distinguish errors from denials. Expired or revoked credentials require sign-in again.

## 11.4 Browser flow

1. A protected HTML navigation without a grant starts a server-owned transaction for the resolved destination. Preserve the local path and query. Redirect to the trusted public server origin under `/auth/viewer/`. Validate the destination against the live host binding. Never accept arbitrary return URLs.
2. Render only forge-pages branding with automatic light and dark themes. Show a password form or an explicit **Continue with [forge]** action. A valid central password grant or same-forge login skips redundant prompts. Always check the target policy and repository.
3. For OAuth reuse the configured application and `/auth/{forge}/callback`. Bind distinct single-use state to the browser, forge, flow and transaction. Separate viewer, CLI and dashboard completions. Keep credentials on the server. A denial offers account switching without disclosing repository or owner metadata.
4. Return a single-use code valid for 60 seconds to a reserved server handler on the exact destination. Bind redemption to the initiating browser, host, environment and current policy. Consume atomically, set a local session and redirect to the clean original URL. Exclude codes from logs, referrers, deployed content and caches. Reject replay, host changes, stale policies and expired transactions.
5. Serve `/.forge-pages/logout` on protected hosts. Offer logout from this policy across its hosts or all viewer sessions. Confirm state changes with CSRF-protected requests. The page's link to the site is valid for ten minutes. When it is unknown, say that the viewer may still be signed in, never that they are signed out. Policy logout must allow the viewer to choose a different identity before automatic sign-in resumes.

Use opaque, random, host-only HttpOnly cookies with SameSite protection and Secure on HTTPS. Keep central and destination sessions separate. Never set parent-domain cookies. Store revocable sessions in SQLite. Both password and OAuth sessions default to seven days, configurable independently. Local grants cannot outlive central authorization. Encrypt viewer OAuth credentials separately from management identities using the existing encryption infrastructure. Delete them when their last viewer session ends.

The UI is a client-rendered Angular CLI application in the pnpm workspace at `web/`, with standalone components, routing, Spartan NG and Tailwind CSS. Use the [shared Angular workspace](12-web-management.md) with a dedicated viewer entry point and system theme. Exclude SSR and operator branding. Embed the compiled assets in Go. Limit SPA fallback to viewer UI routes. Go owns authentication, callbacks, authorization and session changes.

## 11.5 Project tokens

Use the existing `fp_` bearer format, hashed storage, token commands and `FORGE_PAGES_TOKEN`. Preserve the repository and owner ID checks, creator credential checks for private repos, descriptions, last use, one-time secret display and revocation. A transfer invalidates the token. Deleting its creator or project revokes it. CLI expiry defaults to 365 days and accepts `never`. Preserve existing API expiry semantics.

| Immutable scope     | Capability                 |
| ------------------- | -------------------------- |
| `preview:read`      | Fetch protected previews   |
| `preview:deploy`    | Deploy and delete previews |
| `production:read`   | Fetch protected production |
| `production:deploy` | Deploy production          |

Combine scopes explicitly. Omitted scopes default to `preview:deploy` only. An optional positive PR number restricts every preview operation to that PR and excludes production scopes. Reject unknown scopes and invalid combinations. Replace a token to change its grants. Read scopes authorize both protected modes independently of viewer sessions and password rotation. Never grant a cookie, management rights or implicit read access on deployment.

Check token existence, expiry, scope and PR binding on every request. Deployments and preview deletions verify repository ownership live. For protected site reads, cache a successful ownership check per token for at most 60 seconds, including verification of the creator's forge access for private repositories. A transfer or loss of that access can therefore take up to 60 seconds to block reads. Never reuse an expired result when the forge is unavailable. Explicit token revocation takes effect immediately.

Migrate existing tokens in place, retaining hashes and expiry. Every old token gets `preview:deploy`. Only those with production enabled also get `production:deploy`. Remove the old production flag. Never silently narrow an old production request to the preview default.

## 11.6 Serving and abuse controls

After host resolution and server-owned routing, guard every site request before repo redirects, headers, file lookup, directory handling, conditional or range requests, SPA fallback and custom errors. Keep server-owned TLS challenges, login and diagnostics separate. Never send bearer credentials to a different host. Clients should use the final serving hostname for authenticated automation.

| Request to a protected environment                                         | Result                          |
| -------------------------------------------------------------------------- | ------------------------------- |
| Unauthenticated browser document navigation                                | Redirect to central login       |
| Missing credentials on assets, machine requests or non-navigation requests | 401 without HTML login redirect |
| Invalid bearer, even with a valid cookie                                   | 401                             |
| Valid credentials with insufficient scope or membership                    | 403                             |
| Required forge verification unavailable                                    | 503                             |
| Throttled password attempt                                                 | 429 with `Retry-After`          |

Force `Cache-Control: private, no-store` and `X-Robots-Tag: noindex, nofollow, noarchive` on protected responses, including errors and redirects, and on authentication pages. Repo rules cannot override these. Preserve public caching and public preview noindex. Protection cannot recall old downloads, cached public responses or content served by an installed service worker.

Default to five failed password attempts per minute per IP and policy, and 30 per minute per IP across projects. Count an attempt from when it starts, so concurrent attempts cannot exceed the limits, and run at most three password checks per IP at once. Wait at most two seconds for a hashing slot; otherwise answer 503 with `Retry-After`. Increase cooldown for repeated failures. Limit the sign-ins one IP starts to 60 per minute, and keep at most five pending sign-ins per browser and site host. Use a trustworthy client IP and bounded counters: the TCP peer, or behind a configured trusted proxy the right-most `X-Forwarded-For` address that is not a trusted proxy. Never lock a whole policy globally. Three-word secrets have limited guessing resistance. Prefer private mode for sensitive sites.

Log structured password successes and failures, OAuth and authorization failures, throttling, policy changes, rotations and token creation or revocation. Exclude secrets, hashes, cookies, bearer headers, callback codes and sensitive URL parameters. No separate audit database.
