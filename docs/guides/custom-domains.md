# Custom domains

> The [managed TLS design](../spec/10-managed-tls.md) is planned. The current release still uses production Caddy. Use the guide from your installed release for live operations.

Serve a project's **production** site on your own hostnames, e.g. `docs.tool.com` instead of `docs.pages.example.com`, plus `www.docs.tool.com` or `docs.dev` redirecting to it. Previews always stay on the base domain (`pr-42.docs.pages.example.com`). Reference: [spec 4.3](../spec/04-routing-and-serving.md#43-custom-domains), [ADR-0010](../adr/0010-multiple-custom-domains.md).

Examples below use the project `docs` on the server `pages.example.com`. Find your project name with `git pages project list`; it's also the first label of your production URL.

## 1. Declare the domains

Add them to `forge-pages.yml` at the repository root:

```yaml
domains:
  - docs.tool.com # primary
  - www.docs.tool.com # redirects to docs.tool.com
  - docs.dev # redirects to docs.tool.com
```

- The **first** domain is the **primary**. Once it's verified and TLS-ready, every other ready domain answers with a `302` to the same path and query on the primary, and the primary is the production URL the server reports (deploy output, CI environments, `git pages project show`).
- A single domain can use the shorthand `domain: docs.tool.com`. Setting both `domain` and `domains` is an error.
- At most 5 domains per project (`domains.max_per_project` in `server.yml`). Further domains are ignored with a warning.
- Only **production deploys** apply them. A PR that changes `domains:` gets a warning and claims nothing, so merge the change first.
- A domain under the server's base domain (`*.pages.example.com`) is ignored.
- `www` isn't added for you: list every host you want served.

## 2. Deploy production and get the TXT values

The first production deploy that lists a domain creates a **claim** for it, with a random verification value. Every domain gets its own claim and its own value. The value doesn't exist before that deploy, so you can't add the TXT record in advance.

The deploy log shows a warning with the records to create. You can show them again at any time. `status` shows the result of the last check, and lists only the records that check found missing or wrong:

```sh
git pages domain status docs
```

```
docs: docs.tool.com (primary) is not verified (last checked 2026-12-14 09:30): TXT record _forge-pages.docs.tool.com is missing or has another value; docs.tool.com has no A/AAAA records.
  Add the TXT record _forge-pages.docs.tool.com = "<value 1>".
  Point docs.tool.com to docs.pages.example.com with a CNAME, or use A record 203.0.113.10 and AAAA record 2001:db8::1.
  TLS: not requested (waits for DNS verification).
docs: www.docs.tool.com is not verified (last checked 2026-12-14 09:30): TXT record _forge-pages.www.docs.tool.com is missing or has another value.
  Add the TXT record _forge-pages.www.docs.tool.com = "<value 2>".
  TLS: not requested (waits for DNS verification).

After changing DNS records, run `git pages domain recheck docs` to check them again.
```

## 3. Add the DNS records

Every domain, including those that only redirect, needs **both** a TXT record (proves you control the domain) and a routing record (sends traffic to the server).

| Record                  | Name                         | Value                                                     |
| ----------------------- | ---------------------------- | --------------------------------------------------------- |
| TXT                     | `_forge-pages.docs.tool.com` | the value from `git pages domain status`                  |
| CNAME (subdomains)      | `docs.tool.com`              | `docs.pages.example.com`                                  |
| _or_ A/AAAA (apex, any) | `docs.tool.com`              | the server's IPs, as `git pages domain status` lists them |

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

You don't need to redeploy. Trigger a check of all domains, or of one:

```sh
git pages domain recheck docs
git pages domain recheck docs www.docs.tool.com
```

```
docs: www.docs.tool.com is verified.
  TLS: provisioning.
```

A failed recheck lists the missing or incorrect records, just like `status`. A previously verified domain retains its verification during the grace period if still claimed. Both commands report the failed check so you can fix DNS before detachment.

Otherwise the server rechecks every 6 hours (`domains.recheck_interval`) and on every production deploy.

After DNS verification Forge Pages requests an individual certificate via HTTP-01 in the background. Keep port 80 reachable. Check `git pages domain status <project>` or the TUI Domains tab for TLS progress. Production deploys do not wait for custom domains.

Ready aliases serve production directly while no primary is active. To switch without losing the previous URL, put the new name first and keep the old name listed until the new one is ready. Removing a name releases it immediately. If the active certificate expires, the standard project URL becomes the reported URL until recovery.

## Keeping a domain

- **Keep both records in place** for every domain. The TXT record is checked on every recheck, not just once.
- A domain whose check keeps failing for 7 days (`domains.detach_after`) is **detached**, and the server stops serving and renewing its certificate. The same applies to a claim that never got verified. To claim it again, run another production deploy. That creates a new claim with a **new TXT value**. While the primary is detached, the other domains serve the site directly.
- The first project to verify a domain owns it. While it stays verified, other projects can't claim it (their deploy succeeds with a warning, and their other domains still apply).

## Changing or removing domains

- **Add:** list the domain and deploy production. It gets a new TXT value; the other domains keep theirs.
- **Change the primary:** reorder the list and deploy production. No domain is claimed again, so the TXT values stay the same.
- **Remove:** delete the domain from the list (or the whole `domains:` key) and deploy production. It is released immediately.

## Error messages

`git pages domain status` shows each domain's last check error. The TXT record and the routing are checked separately, so a domain can show one error for each:

| Error                                                              | Fix                                                                                                      |
| ------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------- |
| `TXT record _forge-pages.<domain> is missing or has another value` | TXT record missing, under the wrong name, or not propagated yet. The value changes with every new claim. |
| `<domain> has no A/AAAA records`                                   | Add the routing record. A CNAME must point at exactly `<project>.<base domain>`.                         |
| `<domain> points at <ip>, which is not this server`                | A stale A/AAAA record, a CDN proxy, or an AAAA record where the server has no IPv6.                      |
| `can't resolve the server's own address (…)`                       | Operator: the server can't resolve its base domain. Set `domains.server_addresses` in `server.yml`.      |
| `already verified by another project`                              | Another project owns the domain. Remove it there first.                                                  |

## For operators

- The server checks DNS with its own resolver. If the base domain doesn't resolve to the public IPs from inside the host (split DNS, NAT), set `domains.server_addresses` in `server.yml`.
- `domains.max_per_project` (default 5) caps how many domains, and so certificates, one project can claim.
- Custom domain DNS remains under your control, including when you claim the parent of the base domain. Forge Pages never modifies it.
