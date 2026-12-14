# 4. Routing, domains & serving

## 4.1 Hostnames

With base domain `pages.example.com` and repo `github.com/acme/docs`:

| Host                                                         | Serves                                                                                                              |
| ------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------- |
| `pages.example.com`                                          | The server itself: `/api/v1`, `/auth/*`, and a minimal plain-text landing response                                  |
| `docs.pages.example.com`                                     | Production of the project                                                                                           |
| `pr-42--docs.pages.example.com`                              | Preview for PR/MR #42                                                                                               |
| `docs.tool.com`                                              | Production, via a verified custom domain                                                                            |
| `www.docs.tool.com`                                          | `302` to the same path on the primary custom domain `docs.tool.com`, once that is verified                          |
| `localhost`, an IP, a single-label name (`forge-pages:8080`) | The server itself, when it isn't a site (direct access: health checks, a CLI on the same host or container network) |
| anything else                                                | `404` (built-in page)                                                                                               |

The preview prefix is always `pr-<n>--`, including for GitLab merge requests. Every site is one level below the base domain, so one `*.pages.example.com` certificate covers all of them. Rationale and trade-offs: [ADR-0003](../adr/0003-hostname-scheme.md).

## 4.2 Project names

The default is the repository name, `<repo>`. If that name is already taken or reserved, the default falls back to `<repo>-<owner-path>`:

- The owner path is the namespace path, **innermost segment first** for GitLab subgroups: `gitlab.com/acme/web/docs` → `docs`, or `docs-web-acme` if `docs` is taken.
- Normalized to a DNS label: lowercase, any character outside `[a-z0-9-]` → `-`, runs of `-` collapsed, leading/trailing `-` trimmed.
- If longer than 48 characters, it's truncated to 41 characters + `-` + a 6-hex hash of the full repo path. The limit leaves room for the `pr-<n>--` preview prefix within the 63-character DNS label limit.
- Reserved names (`api`, `www`, `admin`, `auth`, `_*`, `pr-<digits>--*`, …) are never used: `acme/api` gets `api-acme`.

**Binding.** The first project to use a name binds it permanently (until the project is deleted). A rename of the repo or owner does **not** change the name. Default names pick the first free candidate, so `github.com/acme/docs` deployed first gets `docs` and `github.com/alice/docs` deployed later gets `docs-alice`. If both candidates are taken (e.g. a third `acme/docs` after `github.com/acme/docs` got `docs` and `gitlab.com/acme/docs` got `docs-acme`), or a `name:` override is taken, the deploy fails with:

```
error: project name "docs-acme" is already used by gitlab.com/acme/docs.
       Set `name: <other-name>` in forge-pages.yml (applies on the next production deploy).
```

**Override.** `name:` in the repo config overrides the default. It is applied on production deploys only, and subject to the same binding rules. A renamed project releases its old name immediately; old hostnames are not redirected in v1.

## 4.3 Custom domains

- Declared in the repo config: `domains: [docs.tool.com, www.docs.tool.com]`, or `domain: docs.tool.com` for one. Applied on **production deploys only**, so a PR can never claim a domain. At most `domains.max_per_project` (default 5) per project; further domains are ignored with a warning. Rationale: [ADR-0010](../adr/0010-multiple-custom-domains.md).
- Each domain is a separate **claim**. A production deploy reconciles the claims with the list: listed domains keep their claim, new ones are claimed, unlisted ones are released immediately. A domain that can't be claimed (verified by another project, under the base domain, over the limit) gets a warning; the others still apply.
- **Verification** of each domain (checked on deploy, then every 6 hours, and on `git pages domain recheck <project> [domain]`):
  - Publish the TXT record shown by `git pages domain status <project>` at `_forge-pages.docs.tool.com`. Its value is unique to the claim.
  - Route the hostname to the instance with `CNAME docs.tool.com → docs.pages.example.com` or A/AAAA records pointing at the server.
  - Previously verified domains can keep their existing records while the same claim remains attached. A new claim requires its own TXT value.
- The first project to verify a domain owns it. A domain already verified by another project is rejected.
- A domain that fails verification for 7 days in a row is detached (and its cert is no longer approved).
- **Primary domain**: the first domain in the list. Once it is verified, `GET`/`HEAD` requests to the project's other verified domains get a `302` with `Cache-Control: no-store` to the same path and query on it (before the repo's redirect rules), and it is the production URL the server reports. While it is unverified, detached or unclaimed, the other verified domains serve production directly, and the base-domain host is reported.
- Custom domains serve **production only**. Previews always use the base domain.
- `www.` isn't added automatically. Users list every host they want.

## 4.4 TLS & reverse proxy

The server speaks **plain HTTP only**. TLS is the reverse proxy's job ([ADR-0004](../adr/0004-tls-via-reverse-proxy-caddy.md)). **Caddy is the reference proxy**, and the project ships a Caddyfile and docker-compose.

- **Base domain and sites**: one wildcard certificate for `pages.example.com` and `*.pages.example.com`, obtained via the ACME DNS-01 challenge. It covers production (`docs.pages.example.com`) and previews (`pr-42--docs.pages.example.com`). The reference stack uses Caddy with the Porkbun DNS module; other DNS providers need Caddy built with their module.
- **Custom domains**: certificates are issued per host on first request (Caddy's `on_demand_tls`, HTTP-01). Before issuing, Caddy asks `GET /tls/ask?domain=<host>` on the server's **separate internal listener** (default `127.0.0.1:8081`, never public). It returns `200` only for:
  - the base domain,
  - `<project name>.<base>` for existing projects,
  - `pr-<n>--<project name>.<base>` for existing previews,
  - verified custom domains.

  With the wildcard in place, Caddy only asks for custom domains; the base-domain answers keep `/tls/ask` usable for proxies without a wildcard.

- Using a dedicated registered domain for pages is recommended (see [Security](08-security.md)).
- **DNS**: the operator creates `pages.example.com` and `*.pages.example.com`, and gives the proxy API access to the zone for DNS-01.

## 4.5 Serving rules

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
- Precompressed `.br`/`.gz` siblings are **not** in v1 (on-the-fly compression is left to Caddy).
