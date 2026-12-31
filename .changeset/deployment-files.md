---
'forge-pages': minor
---

Browse the files of every retained deployment in the dashboard, the terminal UI and the CLI. This needs write permission on the repository.

- **Dashboard.** "Browse files" on a deployment opens its folders. Text and images show a preview, and every file can be downloaded. HTML is shown as source and never runs.
- **Terminal UI.** A deployment has a Files tab. `enter` opens a folder, `esc` goes back and `d` downloads a file to the current directory.
- **CLI.** `git pages deployment files <project> <id> [<folder>]` lists a folder. `git pages deployment download <project> <id> <file>` saves a file. `--output` chooses where, `-` writes to stdout and `--force` replaces an existing file.
- **API.** New operations `GET /projects/{p}/deployments/{id}/files` and `…/files/content`. Deployments have the capability `view_files`, and the detail of an active one has `site_url`.

Writers and server admins see the files of protected sites without the site's password or sign-in. What the server keeps doesn't change: the newest three production deployments (`production.keep_deployments`) and the latest one of each preview.
