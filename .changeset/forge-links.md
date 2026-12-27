---
'forge-pages': minor
---

The dashboard, terminal UI and CLI link to the forge: repositories, organizations, groups and users, branches, tags, commits, and pull and merge requests.

- **CI runs.** Deployments made with a CI identity token now record their run, workflow and who triggered them, and link to all three. Deployments from before the upgrade and those made with a project token don't have this. Everyone who can read the repository sees the username.
- **Dashboard.** `PR 42` now opens the pull request. "Open preview" opens the site. The command palette can open a project's repository.
- **Terminal UI.** `enter` on a deployment shows its details. `o` opens the selected row's main link, which on Deployments is the CI run, and `g` lists all of them. When no browser opens, for example over SSH, a dialog shows the URL.
- **CLI.** `project show` and `deployment show` print the links and the CI details. In `deployment show`, "Triggered by" and "CI subject" replace the creator after the date.
- **API.** New fields `links` on projects and deployments, `ci` on deployments, `pull_request_url` on previews and project tokens, `forge_url` on namespaces, members, identities and repositories, and `namespace_url` on repositories.

**Operators:** links use each forge's `url` from `server.yml`. Set it to an address that browsers can reach. The upgrade adds a database column automatically.
