# 8. Security

## 8.1 Trust model

| Actor                | Trusted for                                                                           |
| -------------------- | ------------------------------------------------------------------------------------- |
| Configured forges    | Identity (OAuth), repository/namespace permissions, CI identity tokens                |
| CI jobs              | Deploying the repository and ref proven by their token, nothing more                  |
| Deploy token holders | Previews of one repo; production only if explicitly allowed                           |
| Accounts             | Enabling namespaces they administer on the forge; managing repos per forge permission |
| Site content         | **Untrusted.** Served as-is, never executed server-side                               |

## 8.2 Threats & mitigations

**Anyone on github.com/gitlab.com can mint a valid CI identity token.**
→ Deploys require an _enabled namespace_. A valid signature is necessary but not sufficient.

**Namespace or repo rename/recreation ("resurrection") attacks.**
→ Namespaces, projects and name bindings are keyed by immutable forge IDs, never by paths. **Exception**: GitLab namespace matching uses `namespace_path` (it covers subgroups). If an enabled GitLab group is renamed or deleted and someone else registers the old path, their repos would match. Mitigation: the server refreshes enabled GitLab namespaces by ID daily (using the enabling account's token, or anonymously for public groups). It disables any namespace whose path no longer matches, and logs a warning.
→ **Forgejo 15 tokens carry only paths.** The server resolves the repository on the forge, by path, at the time of each deploy, and binds by the IDs the forge returns. A token issued for `acme/docs` is therefore attributed to whatever repository has that path at deploy time; since tokens are short-lived (≤ `oidc.max_token_age`), the window is a rename or re-creation within minutes of the token being issued. IDs are never parsed out of names or `sub`.

**A PR promotes itself to production or claims a domain or name.**
→ Production requires `ref == refs/heads/<production branch>`, enforced server-side ([ADR-0007](../adr/0007-production-rules-enforced-server-side.md)). `name` and `domain` from the repo config are only applied on production deploys. A preview token can only write its own `pr-<n>` (GitHub: number taken from the token). On GitLab, MR numbers are CLI-supplied, so a pipeline in the same project could overwrite another MR's preview. That's accepted, because it requires write access to the same project.

**Fork PRs.**
→ GitHub doesn't grant `id-token: write` to `pull_request` runs from forks, so fork PRs get no preview. Docs **must warn against `pull_request_target`** for deploys, because it runs with base-repo credentials on untrusted code.

**Malicious site content (phishing, cookie tossing, XSS against other sites).**
→ Every project and preview has its own origin (hostname). They do share a registrable domain, though, so:

- Operators should use a **dedicated registered domain** for pages (not their company domain).
- For public multi-tenant servers, they should consider adding the base domain to the Public Suffix List.
- The server never sets cookies on site hosts. The API host (`pages.example.com`) only uses bearer tokens, never cookies.
- Previews send `X-Robots-Tag: noindex`.

**Archive attacks (path traversal, symlinks, zip bombs).**
→ Entries with `..`, absolute paths, symlinks, hardlinks or device files are rejected. Extracted size and file count are enforced while streaming.

**Leaked deploy token.**
→ Repo-scoped, previews-only by default, optional expiry, stored hashed, revocable. Prefer OIDC.

**Stolen session token.**
→ Opaque and revocable (`logout`, admin `user remove`), with a limited TTL. Stored with 0600 permissions.

**Forge OAuth tokens at rest.**
→ Encrypted with `encryption_key_file`, used only for read operations, and refreshed or discarded on logout.

**TLS certificate abuse via on-demand issuance.**
→ `/tls/ask` approves only existing hosts and verified domains, and is reachable only on the internal listener.

**Unclaimed server.**
→ First login wins ([ADR-0008](../adr/0008-first-login-becomes-admin.md)). A loud startup warning appears until the server is claimed. Docs say to claim before exposing it.

**Resource exhaustion.**
→ Upload/extract limits, one concurrent deploy per project, and preview TTL. Per-namespace quotas are on the roadmap.

## 8.3 OIDC validation checklist

- [ ] `iss` is in the configured forges, and JWKS is fetched only from that issuer's discovery document
- [ ] `alg` is restricted to the issuer's advertised algorithms; `none` and HMAC are rejected
- [ ] `aud` equals the configured audience
- [ ] `exp`, `nbf` and `iat` are checked with ≤ 60 s clock skew, and token age is ≤ 10 min
- [ ] Repo and namespace IDs come from claims, never from request metadata
