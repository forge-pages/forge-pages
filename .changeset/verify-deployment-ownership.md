---
"forge-pages": patch
---

Enforce production branch and merge request rules for GitLab CI, check repository ownership when issuing or using deploy tokens, and bound archive extraction and pending logins.

Browser login now requires a confirmation code from the browser in the CLI or TUI. Upgrade the CLI with the server and restart pending logins. Existing sessions stay valid.

New custom-domain claims require a unique TXT record in addition to DNS routing. Existing verified claims can keep their DNS records. Private-repository deploy tokens require a usable linked forge login for their creator. Create new tokens after transfers and rotate tokens for repositories transferred before this release.
