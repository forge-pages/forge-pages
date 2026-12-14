---
"forge-pages": minor
---

Previews move from `pr-<n>.<project>.<base>` to `pr-<n>--<project>.<base>`, so one `*.<base>` wildcard certificate covers every site. The compose stack now runs `ghcr.io/forge-pages/caddy` (Caddy with the Porkbun DNS module) and gets that certificate via DNS-01; custom domains still get on-demand certificates.

Before updating: enable API access for the pages domain at Porkbun, create an API key and add `PORKBUN_API_KEY` and `PORKBUN_API_SECRET_KEY` to `.env` (or re-run `./fp-infra setup`). Existing previews are served under the new hosts right away; links in PR comments update with the next push. Project names are now capped at 48 characters, and names starting with `pr-<digits>--` are reserved.
