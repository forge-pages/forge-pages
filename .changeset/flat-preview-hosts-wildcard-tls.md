---
"forge-pages": minor
---

Previews move from `pr-<n>.<project>.<base>` to `pr-<n>--<project>.<base>`, so one `*.<base>` wildcard certificate covers every site. The compose stack now runs `ghcr.io/forge-pages/caddy` (Caddy with the Porkbun DNS module) and gets that certificate via DNS-01; custom domains still get on-demand certificates.

For the first upgrade, enable API access for the pages domain at Porkbun and create an API key. Run `./fp-infra backup`, `./fp-infra checkout`, `./fp-infra setup`, `./fp-infra pull` and `./fp-infra start` separately. The old `update` command cannot load the new Compose settings. Setup prompts for both Porkbun keys.

PR comments get the new preview links on the next push. Project names are now capped at 48 characters, and names starting with `pr-<digits>--` are reserved.
