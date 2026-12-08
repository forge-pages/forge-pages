---
"forge-pages": minor
---

Add `forge-pages-server restore <snapshot-dir>` to restore the database and deployment files while the server is stopped. Use `restore --check` to verify a snapshot without changing it. The Compose helper uses these commands for `backup-restore` and `backup-verify`.
