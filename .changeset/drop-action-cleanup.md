---
"forge-pages": minor
---

Remove the `delete` input from the deploy action and the preview cleanup jobs
from the GitHub and Forgejo workflow templates, so no preview token secret is
needed. Previews expire after the server's preview TTL, or can be deleted with
`git pages preview delete <project> <n>`. Remove `delete:` from workflows that
use the action.
