# 4. Routing, domains & serving

## 4.1 Hostnames

With base domain `pages.example.com` and repo `github.com/acme/docs`:

| Host                                                         | Serves                                                                                                                         |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------ |
| `pages.example.com`                                          | Management routes, `/api/v1`, `/healthz` and `/auth/*`. Text landing page when management UI is disabled                       |
| `docs.pages.example.com`                                     | Production of the project                                                                                                      |
| `pr-42.docs.pages.example.com`                               | Preview for PR/MR #42                                                                                                          |
| `docs.tool.com`                                              | Production, via a verified, TLS-ready custom domain                                                                            |
| `www.docs.tool.com`                                          | `302` to the same path on the primary custom domain `docs.tool.com`, once both domains are ready                               |
| `localhost`, an IP, a single-label name (`forge-pages:8080`) | The API in [local HTTP mode](05-configuration.md#local-http-mode) when the host isn't a site. Otherwise port 80 returns `404`. |
| anything else                                                | `404` (built-in page)                                                                                                          |

Serve [dashboard routes](12-web-management.md) only on the configured public host. Other hosts that reach the API, such as the base domain when `public_url` names another host or a local HTTP address, get the text landing page at `/` and `404` for dashboard paths. Keep site content and custom domains outside both application fallbacks. Unknown API endpoints retain API errors.

Outside local HTTP mode, port 80 only answers ACME challenges and redirects known hosts to HTTPS. It never serves the API or a site.

The preview prefix is always `pr-<n>`, including for GitLab merge requests. Rationale and trade-offs: [ADR-0003](../adr/0003-hostname-scheme.md).

## 4.2 Project names

The default is the repository name, `<repo>`. If that name is already taken or reserved, the default falls back to `<repo>-<owner-path>`:

- The owner path is the namespace path, **innermost segment first** for GitLab subgroups: `gitlab.com/acme/web/docs` → `docs`, or `docs-web-acme` if `docs` is taken.
- Normalized to a DNS label: lowercase, any character outside `[a-z0-9-]` → `-`, runs of `-` collapsed, leading/trailing `-` trimmed.
- If longer than 63 characters, it's truncated to 56 characters + `-` + a 6-hex hash of the full repo path.
- Reserved names (`api`, `www`, `admin`, `auth`, `_*`, …) are never used: `acme/api` gets `api-acme`.

**Binding.** The first project to use a name holds it until explicit project rename or deletion. A rename of the repo or owner does **not** change the name. Default names pick the first free candidate, so `github.com/acme/docs` deployed first gets `docs` and `github.com/alice/docs` deployed later gets `docs-alice`. If both candidates are taken (e.g. a third `acme/docs` after `github.com/acme/docs` got `docs` and `gitlab.com/acme/docs` got `docs-acme`), or a `name:` override is taken, the deploy fails with:

```
error: project name "docs-acme" is already used by gitlab.com/acme/docs.
       Set `name: <other-name>` in forge-pages.yml (applies on the next production deploy).
```

**Override.** Only a production deploy can change `name:`. The same binding rules apply. Production and previews keep their old names until the replacement DNS and required certificates are ready. A successful [activation](03-deployments.md#35-activation-retention-rollback) releases the old name without redirects. A failed rename leaves the old URLs working.

## 4.3 Custom domains

- Declared in the repo config: `domains: [docs.tool.com, www.docs.tool.com]`, or `domain: docs.tool.com` for one. Applied on **production deploys only**, so a PR can never claim a domain. At most `domains.max_per_project` (default 5) per project; further domains are ignored with a warning. Rationale: [ADR-0010](../adr/0010-multiple-custom-domains.md).
- Each domain is a separate **claim**. A production deploy reconciles the claims with the list: listed domains keep their claim, new ones are claimed, unlisted ones are released immediately. A domain that can't be claimed (verified by another project, under the base domain, over the limit) gets a warning; the others still apply.
- **Verification** of each domain (checked on deploy, then every 6 hours, and on `git pages domain recheck <project> [domain]`):
  - Publish the TXT record shown by `git pages domain status <project>` at `_forge-pages.docs.tool.com`. Its value is unique to the claim.
  - Route the hostname to the instance with `CNAME docs.tool.com → docs.pages.example.com` or A/AAAA records pointing at the server.
  - Previously verified domains can keep their existing records while the same claim remains attached. A new claim requires its own TXT value.
- The first project to verify a domain owns it. A domain already verified by another project is rejected.
- A domain that fails verification for 7 days in a row is detached (and certificate management stops).
- **Readiness.** Verify each claim independently, then request its HTTP-01 certificate asynchronously. Only verified hosts with usable TLS may serve or redirect. A failing DNS recheck during the verification grace period does not by itself revoke readiness.
- **Primary domain.** The first listed name is the configured primary. When ready it becomes the reported production URL. While switching, a retained, ready previous primary remains the target until the replacement is ready. Release omitted names immediately. If no target is eligible or the active certificate expires, report the standard project URL and serve ready aliases directly. Restore the configured primary automatically on recovery.
- Other ready aliases redirect `GET` and `HEAD` to the active primary with `302` and `Cache-Control: no-store`, keeping path and query before applying repo rules. The standard project host continues to serve production.
- Custom domains serve **production only**. Previews always use the base domain.
- `www.` isn't added automatically. Users list every host they want.

## 4.4 Managed HTTPS

The production server terminates HTTPS with CertMagic. One wildcard covers production sites, and each project shares one wildcard across all its previews. The API and verified custom domains receive individual certificates. No request can trigger issuance. An unknown site with wildcard coverage returns the generic 404.

See [managed TLS and DNS](10-managed-tls.md) for DNS ownership, challenges and recovery, and [ADR-0004](../adr/0004-managed-tls.md) for the decision.

## 4.5 Serving rules

Apply the [viewer access check](11-protection.md#116-serving-and-abuse-controls) before the rules below on every serving hostname. All production aliases share the same policy. Protected response headers take precedence over defaults and repo configuration.

For a request to a resolved environment, the server resolves the path in this order:

1. **Redirect rules** from the deployment's repo config (first match wins).
2. **Exact file**. A directory path without a trailing slash is redirected with `301` to the path with `/`, and a directory with a slash serves its `index.html`.
3. **Clean URLs** (default on): `/about` → `/about.html`.
4. **SPA fallback** (if `spa: true`): `/index.html` with status `200` for paths without a file extension.
5. **Custom 404**: the configured `not_found` file (default `404.html`) with status `404`.
6. Built-in 404.

Then:

- **Header rules** from the repo config are applied after resolution.
- **Defaults**: `ETag`/`Last-Modified` with conditional requests, `Content-Type` by extension, `Cache-Control: public, max-age=0, must-revalidate` unless overridden.
- **Previews** always add `X-Robots-Tag: noindex`.
- Only `GET`/`HEAD`. Range requests are supported.
- Precompressed `.br`/`.gz` siblings are **not** in v1 (the server negotiates gzip and zstd on the fly).
