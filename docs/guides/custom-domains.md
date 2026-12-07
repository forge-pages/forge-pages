# Custom domains

Serve a project's **production** site on your own hostname, e.g. `docs.tool.com` instead of `docs-acme.pages.example.com`. Previews always stay on the base domain (`pr-42.docs-acme.pages.example.com`). Reference: [spec 4.3](../spec/04-routing-and-serving.md#43-custom-domains).

Examples below use the project `docs-acme` on the server `pages.example.com`. Find your project name with `git pages project list`; it's also the first label of your production URL.

## 1. Declare the domain

Add it to `forge-pages.yml` at the repository root:

```yaml
domain: docs.tool.com
```

- One domain per project.
- Only **production deploys** apply it. A PR that adds `domain:` gets a warning and claims nothing, so merge the change first.
- A domain under the server's base domain (`*.pages.example.com`) is ignored.

## 2. Deploy production and get the TXT value

The first production deploy with `domain:` set creates a **claim** with a random verification value. The value doesn't exist before that deploy, so you can't add the TXT record in advance.

The deploy log shows a warning with the records to create. You can show them again at any time:

```sh
git pages domain status docs-acme
```

```
docs-acme: docs.tool.com is NOT verified: no TXT _forge-pages.docs.tool.com = "<value>"

Add the TXT record _forge-pages.docs.tool.com = "<value>".
Point docs.tool.com to docs-acme.pages.example.com with a CNAME, or use A/AAAA records for this server.
```

## 3. Add the DNS records

You need **both** a TXT record (proves you control the domain) and a routing record (sends traffic to the server).

| Record                  | Name                         | Value                                      |
| ----------------------- | ---------------------------- | ------------------------------------------ |
| TXT                     | `_forge-pages.docs.tool.com` | the value from `git pages domain status`   |
| CNAME (subdomains)      | `docs.tool.com`              | `docs-acme.pages.example.com`              |
| _or_ A/AAAA (apex, any) | `docs.tool.com`              | the server's IPs (same as the base domain) |

- **Apex domains** (`tool.com`) can't have a CNAME. Use A/AAAA records, or your provider's ALIAS/ANAME/CNAME flattening, which resolves to the server's IPs and passes the same check.
- **A/AAAA records must all point at the server.** The server compares every address against `domains.server_addresses` from `server.yml`, or against whatever the base domain resolves to if that isn't set. Leave out an AAAA record if the server has no IPv6.
- **No CDN proxying.** Proxied records (e.g. Cloudflare's orange cloud) hide the CNAME and return the CDN's IPs, so verification fails. Set them to _DNS only_.
- Many DNS UIs append the zone automatically. In the `tool.com` zone, enter `_forge-pages.docs`, not `_forge-pages.docs.tool.com`, or you'll end up with `_forge-pages.docs.tool.com.tool.com`.

Check with:

```sh
dig +short TXT _forge-pages.docs.tool.com
dig +short docs.tool.com
```

## 4. Verify

You don't need to redeploy. Trigger a check:

```sh
git pages domain recheck docs-acme
```

```
docs-acme: docs.tool.com is verified.
```

Otherwise the server rechecks every 6 hours (`domains.recheck_interval`) and on every production deploy.

Once the domain is verified, the first HTTPS request to `https://docs.tool.com` makes Caddy issue a certificate, which takes a few seconds. Before verification the host gets **no certificate** (a TLS error in the browser). That's intended: the server only approves certificates for verified domains.

## Keeping a domain

- **Keep both records in place.** The TXT record is checked on every recheck, not just once.
- A domain whose check keeps failing for 7 days (`domains.detach_after`) is **detached**, and its certificate is no longer approved. The same applies to a claim that never got verified. To claim it again, run another production deploy. That creates a new claim with a **new TXT value**.
- The first project to verify a domain owns it. While it stays verified, other projects can't claim it (their deploy succeeds with a warning).

## Changing or removing a domain

- **Change:** edit `domain:` and deploy production. The old domain is released immediately, and the new one gets a new TXT value.
- **Remove:** delete `domain:` and deploy production.

## Error messages

`git pages domain status` shows the last check's error:

| Error                                                                     | Fix                                                                                                      |
| ------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `no TXT _forge-pages.<domain> = "…"`                                      | TXT record missing, under the wrong name, or not propagated yet. The value changes with every new claim. |
| `TXT record found, but <domain> has no A/AAAA records`                    | Add the routing record. A CNAME must point at exactly `<project>.<base domain>`.                         |
| `TXT record found, but <domain> points at <ip>, which is not this server` | A stale A/AAAA record, a CDN proxy, or an AAAA record where the server has no IPv6.                      |
| `can't resolve the server's own address (…)`                              | Operator: the server can't resolve its base domain. Set `domains.server_addresses` in `server.yml`.      |
| `already verified by another project`                                     | Another project owns the domain. Remove it there first.                                                  |

## For operators

- The server checks DNS with its own resolver. If the base domain doesn't resolve to the public IPs from inside the host (split DNS, NAT), set `domains.server_addresses` in `server.yml`.
- The reverse proxy needs on-demand TLS gated by `/tls/ask`. The shipped [`Caddyfile`](../../infrastructure/Caddyfile) does this already.
