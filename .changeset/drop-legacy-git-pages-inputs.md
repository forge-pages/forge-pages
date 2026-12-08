---
"forge-pages": minor
---

Retire the old `git-pages` configuration names. Update `GIT_PAGES_*` variables to `FORGE_PAGES_*`, rename the repository config to `forge-pages.yml`, and move the server config from `/etc/git-pages/server.yml` to `/etc/forge-pages/server.yml`. The CLI reads credentials from `$XDG_CONFIG_HOME/forge-pages`, and GitLab jobs write `forge-pages.env` only.

Replace old `gps_` sessions and `gp_` deploy tokens. For custom domains still using `_git-pages` TXT records, use the record shown by `git pages domain status`. The `git pages` command remains available.
