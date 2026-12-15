---
"forge-pages": minor
---

Projects can have several custom domains: `domains: [project.com, www.project.com, project.dev]` in `forge-pages.yml`. The first is the primary domain; the others redirect to it with a `302` once it's verified, and it becomes the production URL the server reports. Each domain is verified on its own, with its own TXT record. `domain:` still works as shorthand for one domain. New server setting `domains.max_per_project` (default 5). `git pages domain recheck <project> [domain]` checks one domain or all.

**Breaking (API):** project and domain status responses return `domains: [...]` instead of `domain`. Update the CLI together with the server.
