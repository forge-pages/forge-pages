---
'forge-pages': minor
---

The dashboard and `git pages tui` open pages with much less waiting. Projects and deployments show what the list already knows while the rest loads, and their tabs are read ahead. The dashboard needs half as many requests, and API responses are sent compressed. The TUI starts with its requests running together.
