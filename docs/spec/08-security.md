# 8. Security

## 8.1 Trust model

| Actor                 | Trusted for                                                                           |
| --------------------- | ------------------------------------------------------------------------------------- |
| Configured forges     | Identity (OAuth), repository/namespace permissions, CI identity tokens                |
| CI jobs               | Deploying the repository and ref proven by their token, nothing more                  |
| Project token holders | Only the granted read and deploy scopes for one repo and optional PR                  |
| Accounts              | Enabling namespaces they administer on the forge; managing repos per forge permission |
| Site content          | **Untrusted.** Served as-is, never executed server-side                               |

## 8.2 Threats & mitigations

**Anyone on github.com/gitlab.com can mint a valid CI identity token.**
→ Deploys require an _enabled namespace_. A valid signature is necessary but not sufficient.

**Namespace or repo rename/recreation ("resurrection") attacks.**
→ Namespaces, projects and name bindings use immutable forge IDs. GitLab subgroup matching also uses the parent group's `namespace_path` prefix. The server checks GitLab namespace paths by ID daily using its members' tokens, or anonymous access for public groups and orphaned namespaces. If the path changes, the server disables the registration. If the API cannot confirm the group exists or is visible, the server keeps its immutable ID enabled and suspends path-based matching until verification succeeds.
→ **Forgejo 15 tokens carry only paths.** The server resolves the repository on the forge, by path, at the time of each deploy, and binds by the IDs the forge returns. A token issued for `acme/docs` is therefore attributed to whatever repository has that path at deploy time; since tokens are short-lived (≤ `oidc.max_token_age`), the window is a rename or re-creation within minutes of the token being issued. IDs are never parsed out of names or `sub`.

**A PR promotes itself to production or claims a domain or name.**
→ Production requires `ref == refs/heads/<production branch>`, enforced server-side ([ADR-0007](../adr/0007-production-rules-enforced-server-side.md)). `name` and `domains` from the repo config are only applied on production deploys. A preview token can only write its own `pr-<n>` (GitHub: number taken from the token). On GitLab, MR numbers are CLI-supplied, so a pipeline in the same project could overwrite another MR's preview. That's accepted, because it requires write access to the same project.

**Fork PRs.**
→ GitHub doesn't grant `id-token: write` to `pull_request` runs from forks, so fork PRs get no preview. Docs **must warn against `pull_request_target`** for deploys, because it runs with base-repo credentials on untrusted code.

**Malicious site content (phishing, cookie tossing, XSS against other sites).**
→ Every project and preview has its own origin (hostname). They do share a registrable domain, though, so:

- Operators should use a **dedicated registered domain** for pages (not their company domain).
- For public multi-tenant servers, they should consider adding the base domain to the Public Suffix List.
- Use separate host-only viewer and management cookies with the `__Host-` prefix on HTTPS. Treat sibling origins as untrusted.
- Previews send `X-Robots-Tag: noindex`.

**Archive attacks (path traversal, symlinks, zip bombs).**
→ Entries with `..`, absolute paths, symlinks, hardlinks or device files are rejected. Extracted size and file count are enforced while streaming.

**Leaked project token.**
→ Repository-bound, preview deployment by default, optional PR binding and expiry, stored hashed, revocable. Prefer OIDC.

**Stolen session token.**
→ Store only the token hash on the server. Protect CLI credentials with mode 0600 and browser credentials with HttpOnly. Enforce expiry and independent revocation on every request.

**Forge OAuth tokens at rest.**
→ Encrypted with `encryption_key_file`, used only for read operations, and refreshed or discarded on logout.

**Certificate issuance and DNS access.**
Only configured hosts, authorized projects and verified domain claims determine the certificate inventory. Never derive issuance or DNS writes from incoming host headers. In production the HTTP listener answers only ACME challenges and redirects, never the API. Require instance admin rights for TLS retries and enforce the [DNS ownership boundary](10-managed-tls.md#102-dns-authority) on every write, including retries. Restrict Porkbun credentials to the intended zone and DNS operations where possible. Compromise of the server could affect other records in that zone, including email. Keep secrets out of logs and site files, restrict TLS storage permissions and encrypt backups.

**Unclaimed server.**
→ First management login wins ([ADR-0008](../adr/0008-first-login-becomes-admin.md)). A loud startup warning appears until the server is claimed. Docs say to claim before exposing it.

**Resource exhaustion.**
→ Upload/extract limits, one concurrent deploy per project, and preview TTL. Per-namespace quotas are on the roadmap.

**Links to the forge.**
→ The server builds them from the configured `url` and stored values ([ADR-0019](../adr/0019-server-built-forge-links.md)). Whoever deploys with a project token chooses the commit and ref freely, so only 7 to 64 hexadecimal digits count as a commit and only full refs as a branch, tag or pull request. Escape each path segment and refuse empty and dot segments. Clients never build a forge URL. The dashboard opens links with `noopener noreferrer`. The CLI and TUI replace control characters and bidirectional overrides in what they print, and pass only `http` and `https` URLs to the system's URL handler, as one argument without a shell.

**Site files on the management origin.**
→ The API can list and send the files of a deployment ([ADR-0020](../adr/0020-deployment-files.md)). A browser must never render one there. Send every file as an `application/octet-stream` attachment with `nosniff`, `sandbox; default-src 'none'` and `no-store`, whatever its name, and never apply the repo config's headers. The dashboard shows bytes only as text or in an `<img>` with a `data:` URL. Validate paths like archive entries and open them confined to the deployment's directory, without following links. Require write permission and a management session. Refuse CI identity and project tokens. The CLI and TUI replace control characters in names and errors, save only under the last part of a path and never overwrite a file without being asked to.

**What a deployment reveals about its CI run.**
→ Store the [claims for display](03-deployments.md#32-authentication) with the deployment, never the token. Everyone who can read the repository sees them, including the username of whoever triggered the run, also where a GitLab project hides its pipelines from them.

## 8.3 OIDC validation checklist

- [ ] `iss` is in the configured forges, and JWKS is fetched only from that issuer's discovery document
- [ ] `alg` is restricted to the issuer's advertised algorithms; `none` and HMAC are rejected
- [ ] `aud` equals the configured audience
- [ ] `exp`, `nbf` and `iat` are checked with ≤ 60 s clock skew, and token age is ≤ 10 min
- [ ] Repo and namespace IDs come from claims, never from request metadata

## Viewer boundary

Apply [protection](11-protection.md) before serving untrusted files. Protect central forms and state changes against cross-site requests, bind authorization codes to the initiating browser and destination, and keep host cookies isolated even between sibling sites. Never trust a client-supplied host or return URL without checking the active binding. Reserve authentication routes ahead of uploaded content. Test hostile redirects, service workers, cookie shadowing and stale sessions on reused hostnames. A site controls its own content once access is granted. Do not send central credentials or reusable cross-site grants to that origin.

## Management browser authentication

[ADR-0014](../adr/0014-management-authentication.md) applies on the exact public origin. Resolve an explicit Authorization header first and reject invalid credentials without cookie fallback. Accept the management cookie only for human operations when `web.enabled` is true. Preserve bearer-only machine operations and explicit CLI linking. A human cookie can authorize preview deletion under ordinary write checks, never upload. Authenticate viewer flows independently.

- Start browser OAuth with a same-origin POST. Bind expiring, single-use state and PKCE to browser, forge, intent (login or link), invite, local return path and the initiating account for linking. Validate the running session again before linking. Reject replay, external redirects and cross-flow callbacks. Use a separate short-lived browser binding that survives the forge redirect. Never put management tokens in URLs. Keep CLI confirmation and viewer grants separate. Limit the damage of unauthenticated starts: one client address may start 30 dashboard and 30 CLI logins per minute, with a cooldown that doubles while it goes on, so a single client can't use up what all of them share. Addresses count as for [passwords](11-protection.md), including `trusted_proxies`. Across all clients, beyond 512 pending dashboard logins a new start displaces the oldest, and dashboard and CLI logins have separate limits of 30 starts per second, so a flood of one can't block the other. Only a sustained flood of one kind from many addresses still refuses other logins of that kind, as do 512 pending CLI logins. Refusals are `login_busy`, with `Retry-After` when the client's own limit applies.
- On login completion issue a fresh opaque credential in `__Host-fp-management` with Secure, HttpOnly, SameSite=Strict, Path=/ and no Domain. Limit lifetime to session expiry. For local HTTP development use a distinct host-only development cookie. Clear it on logout. Linking an identity preserves the current session. Limit Set-Cookie to intended handlers. Treat the shared viewer origin as trusted code and keep separate credentials.
- Refuse every cookie-authenticated API request whose `Sec-Fetch-Site` header is present and is neither `same-origin` nor `none`, reads included: sibling sites are same-site, so SameSite=Strict still sends them the cookie. Bearer requests are unaffected.
- Require the exact configured Origin and a session-bound CSRF header for cookie-authenticated mutations, including logout. Supply the CSRF value through a no-store same-origin session response. Reject missing or mismatched values. Browser bootstrap uses origin validation and a browser-bound transaction before a session exists. No credentialed cross-origin access. Never mutate via GET outside validated OAuth transitions.
- Keep secrets out of logs, referrers, caches and telemetry. Scrub invite fragments immediately. Use restrictive CSP, same-origin scripts, no inline executable content, no framing and no-store for sensitive responses. Test hostile sibling origins, stale sessions and explicit invalid bearer headers. Recheck permissions on every operation.

## Content Security Policy

The dashboard and viewer sign-in page deny resource loads by default. Allow same-origin scripts, stylesheets, images and API connections. Only the dashboard needs `data:` images for file previews. Block workers, framing, native form submissions and inline style attributes. The apps handle forms through their APIs.

Go hashes the embedded Angular import map and gives each HTML response a fresh style nonce. It sets `ngCspNonce` on the root element after the build so Angular can add component styles without changing the import map. Keep the HTML out of caches. The CLI login result, viewer error pages and built-in 404 allow only their own stylesheet by hash. Deployed sites control their own policies through repository headers.
