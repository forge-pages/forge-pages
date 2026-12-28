# Forge links implementation plan

**Status: implemented.** The baseline is 0.6.0. The checkboxes track implementation and verification. Open: checking the links on real deployments (section 5). Section 6 is optional and not part of this change.

The dashboard and the TUI show repositories, commits, branches, pull requests and forge users as plain text. This plan makes each of them open on the forge, and records which CI run, workflow and person produced a deployment.

[Web management](docs/spec/12-web-management.md) · [CLI and TUI](docs/spec/06-cli-and-api.md) · [API contract](docs/spec/13-api-contract.md) · [Frontend architecture](docs/adr/0017-frontend-architecture.md)

## What is missing today

| Thing                         | Dashboard                                      | TUI                             | Data on the server                             |
| ----------------------------- | ---------------------------------------------- | ------------------------------- | ---------------------------------------------- |
| Repository                    | Linked in the project header only, URL guessed | Text                            | Yes                                            |
| Organization, group, user     | Text                                           | Text                            | Yes                                            |
| Production branch             | Text                                           | Text                            | Yes                                            |
| Commit                        | Text, short SHA in a tooltip                   | Text                            | Yes                                            |
| Branch or tag of a deployment | Raw `refs/heads/main`                          | Not shown                       | Yes                                            |
| Pull or merge request         | `PR 42` opens the site, not the PR             | `pr-42` opens the site          | Yes (`preview_number`)                         |
| Linked identities, members    | Text                                           | Text                            | Yes                                            |
| CI identity                   | Raw `oidc:repo:…:ref:…`                        | Not shown                       | Subject only                                   |
| CI run, workflow, actor       | Missing                                        | Missing                         | **No.** The claims are dropped after the check |
| Deployment detail             | Yes                                            | No screen, `enter` does nothing | Yes                                            |

Two existing defects belong to this work:

- `web/projects/management/src/features/project.ts:48` builds the link as `'https://' + forge + '/' + repo`. That is wrong for every forge whose `url` in the server config has another scheme, port or path, and for forges that are no longer configured.
- `openBrowser` in `cli/account.go:159` ignores failures, and the TUI reports "Opened …" anyway. Over SSH nothing opens and the user can't tell.

## Design

**The server builds every link.** It alone knows each forge's type and configured `url`. The dashboard, TUI and CLI show what they receive, so the URL rules exist once, in Go. A missing link means "show plain text". Clients never guess one.

**Store facts, not URLs.** Links are computed on read from the project's current repository path. They follow a renamed or moved repository.

**Links need no forge request.** They add no latency and no rate-limit use, and they don't prove that the target exists. A deleted branch leads to the forge's 404 page.

### URL rules

| Target        | GitHub                                | GitLab                            | Forgejo                              | Gitea                            |
| ------------- | ------------------------------------- | --------------------------------- | ------------------------------------ | -------------------------------- |
| Repository    | `/{repo}`                             | `/{repo}`                         | `/{repo}`                            | `/{repo}`                        |
| Commit        | `/commit/{sha}`                       | `/-/commit/{sha}`                 | `/commit/{sha}`                      | `/commit/{sha}`                  |
| Branch        | `/tree/refs/heads/{branch}`           | `/-/tree/{branch}?ref_type=heads` | `/src/branch/{branch}`               | `/src/branch/{branch}`           |
| Tag           | `/tree/refs/tags/{tag}`               | `/-/tree/{tag}?ref_type=tags`     | `/src/tag/{tag}`                     | `/src/tag/{tag}`                 |
| Pull request  | `/pull/{n}`                           | `/-/merge_requests/{n}`           | `/pulls/{n}`                         | `/pulls/{n}`                     |
| CI run        | `/actions/runs/{run_id}/attempts/{a}` | `/-/pipelines/{pipeline_id}`      | `/actions/runs/{`**`run_number`**`}` | `/actions/runs/{`**`run_id`**`}` |
| Workflow      | `/actions/workflows/{file}`           | `/-/blob/{config_sha}/{file}`     | `/actions?workflow={file}`           | `/actions?workflow={file}`       |
| User or owner | `/{name}`                             | `/{path}`                         | `/{name}`                            | `/{name}`                        |

Forgejo addresses a run by its number within the repository, Gitea's current code by its instance-wide ID. Store both.

No link, only text, when:

- the forge is no longer in the server config
- the SHA isn't 7 to 64 hexadecimal characters (a project token's caller chooses it freely)
- the ref has no `refs/heads/`, `refs/tags/` or `refs/pull/` prefix
- the actor is an app such as `dependabot[bot]`, whose profile URL is a 404
- the workflow file belongs to another repository

Escape each path segment and keep the slashes of `feature/login` and nested groups.

### API

All fields are optional additions, so existing clients keep working.

```yaml
Project.links: { repository, namespace, production_branch }
Deployment.links: { commit, ref, pull_request, run, workflow, actor }
Deployment.ci: { issuer, subject, event, workflow, run_id, run_number, run_attempt, actor }
Preview.pull_request_url: # also on ProjectToken
Namespace.forge_url: # also on Identity, NamespaceMember and Repository
Repository.namespace_url:
```

`created_by` keeps its value. `Deployment.ci` is absent for project tokens and for deployments from before the upgrade.

## 1. Build links on the server

No migration. Existing deployments get commit, ref and pull request links at once.

- [x] Add `server/internal/forge/links.go` with the rules above. Put shared shapes on `base` and override them in `github`, `gitlab` and `forgejo`. Reuse `github.web()`. Tell Gitea and Forgejo apart by the configured type.
- [x] Add the fields to `openapi/forge-pages.yaml` with examples. Run `make generate`.
- [x] Fill them in `projectView`, `deploymentViewOf`, `listPreviews` (pending overrides too), `namespaceViewOf`, `identityViewOf`, the member list and `/repositories`. `deploymentViewOf` and `identityViewOf` need the forge registry and, for deployments, the project.
- [x] Table tests per forge type, including `github.com`, a forge with a port and a path prefix, slashes in branches, nested groups, invalid SHAs, short refs, and an unconfigured forge.

**Exit**: `GET /projects/{p}/deployments` returns correct links for every forge type.

## 2. Record the CI run

- [x] Extend `oidc.Identity` and `Normalize` with run ID, run number, attempt, workflow name, workflow file, workflow SHA and actor. All are optional: a missing claim must never fail a deploy.

  | Field         | GitHub, Forgejo, Gitea | GitLab                              |
  | ------------- | ---------------------- | ----------------------------------- |
  | Run           | `run_id`, `run_number` | `pipeline_id`                       |
  | Attempt       | `run_attempt`          | none                                |
  | Workflow file | `workflow_ref`         | `ci_config_ref_uri` (can be `null`) |
  | Workflow SHA  | `workflow_sha`         | `ci_config_sha`                     |
  | Actor         | `actor`                | `user_login`                        |

- [x] Add migration `0011_deployment_ci.sql`: `ALTER TABLE deployments ADD COLUMN ci TEXT NOT NULL DEFAULT ''`, a JSON object like the existing `config` column. Write it in `attempt.publish`. Never store the token.
- [x] Return `Deployment.ci` and the run, workflow and actor links. Include actor and workflow in the deployment search (`deploymentRows`).
- [x] Give the fake forge's GitHub and GitLab tokens these claims. Forgejo tokens already have most. Serve a simple page for its repository, commit, branch, pull request, run and user URLs, so links work in local development.
- [x] Test upgraded and new databases, backup and restore, and each claim layout with and without the new claims.

**Exit**: a new deployment names its run, workflow and actor. An old one shows no empty fields.

## 3. Dashboard

Build with Spartan components and SimUI compositions only ([ADR-0017](docs/adr/0017-frontend-architecture.md)).

- [x] Add one `fp-forge-link` component to `core/ui.ts`: text plus an external-link icon, a new tab with `noopener noreferrer`, an accessible name such as "Commit 9fceb02 on github.com", and plain text without a URL. Internal links stay without the icon.
- [x] Show refs as `main`, `v1.2` or `PR 42` with a branch, tag or pull request icon. Keep the full ref in a tooltip.

| Page                                   | Change                                                                                                                                                                         |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Project header                         | Server-built repository link, plus a "Repository" button beside "Open site"                                                                                                    |
| Overview                               | Link the branch, active commit, run and actor. Replace "by oidc:repo:…" with "by alice in pages.yml #128"                                                                      |
| Deployment list                        | `#41` stays the internal link. The commit becomes its own forge link. Link the ref, run and actor                                                                              |
| Deployment detail                      | Rows for pull request, commit, ref, CI run, workflow and triggered by. A CI identity section with issuer, subject and event. A project token links to the project's Tokens tab |
| Previews (list and overview)           | `PR 42` opens the pull request. A separate "Open preview" action opens the site, as on Projects                                                                                |
| Projects                               | Link the repository under the name                                                                                                                                             |
| Namespaces (list and detail)           | The name stays internal. Add "Open on github.com" to the detail header and link the members                                                                                    |
| Identities, Accounts, Register project | Link each identity and each discovered repository                                                                                                                              |
| Command palette                        | "Open repository · docs" for each project found                                                                                                                                |

- [x] Add Vitest coverage for the component and ref labels. Extend Playwright with link targets on each page, the no-link case, mobile layout and axe checks.

**Exit**: every row in "What is missing today" is a link in the dashboard, or plain text for a stated reason.

## 4. Terminal UI

`o` keeps its meaning: open the selected row's main link. `g` is new and free on every screen: list everything the row links to.

- [x] Give `row` a list of labelled links beside `url`. `g` opens a menu through the existing `choiceDialog`, for example Site, Repository, Pull request, Commit, CI run, Workflow, Actor. With a single link it opens at once. Show each full URL so it can be copied over SSH.
- [x] Add a deployment detail screen on `enter`, matching the dashboard. Each row carries its own link, so `o` on "Commit" opens the commit.

| Screen                       | `o`                                                                     | `g`                                   |
| ---------------------------- | ----------------------------------------------------------------------- | ------------------------------------- |
| Projects                     | Site (unchanged)                                                        | Site, repository, owner               |
| Overview                     | The row's own target: repository, namespace, branch. Otherwise the site | All of the project's links            |
| Deployments                  | CI run, or the commit without one                                       | PR, commit, ref, run, workflow, actor |
| Previews                     | Preview site (unchanged)                                                | Preview site, pull request            |
| Namespaces, Members, Account | Forge profile                                                           | Same                                  |
| Users                        | First identity's profile                                                | Every identity                        |
| Repositories                 | Repository                                                              | Repository, owner                     |

- [x] Show the ref and actor columns on Deployments when the terminal is wide enough.
- [x] List `o` and `g` in the footer only when the selected row has links. Generate the help text from the key map as now.
- [x] Make `Options.Open` return an error. If the browser can't start, show the URL in a dialog. Only open `http` and `https` URLs: `open` and `xdg-open` also launch files and other schemes.
- [x] Extend `tui_test.go`: single and several links, no links, the detail screen, a failing browser, and narrow terminals.

**Exit**: everything reachable from the dashboard is reachable from the TUI by keyboard.

## 5. CLI output, documentation and release

- [x] Add the links and CI details to `project show` and `deployment show`. `--json` gets them from the API types.
- [x] Update specs 3 (recorded claims), 6 (keys and commands), 8 (stored claims and link safety), 12 (page behavior) and 13 (fields). Update the management guide. Add an ADR for server-built links and stored run facts.
- [x] Add a `minor` changeset. Tell operators that a forge's `url` must be reachable by browsers.
- [x] Run `make generate check-generated lint test test-web e2e-web`.
- [ ] Open every link type once on GitHub, GitLab and Forgejo from a real deployment. For Gitea, check the run link on the oldest supported version.

## 6. Optional: runs of project token deployments

Woodpecker, other CI systems and Forgejo before 15 deploy with a project token, which carries no claims. Their deployments get commit, ref and pull request links but no run. The CLI could send the run's URL (`CI_PIPELINE_URL` on Woodpecker) and actor.

- The server can't verify these values. Accept only `http` and `https`, limit the length, and label them "reported by the client" with their host name.
- The server rejects unknown deploy metadata (`DisallowUnknownFields`), so a new CLI would fail against an older server. Announce support in `GET /server` and send the fields only then.

## Delivery

Phases 1 and 3 already fix most of what is visible, without a migration. Phase 2 only applies to deployments made after the upgrade, so ship it early. 3 and 4 depend on 1 and are independent of each other. Suggested pull requests: 1 and 2 together, then 3, then 4 with 5.

## Risks

- **Who sees the actor.** Everyone who can read a repository sees its deployments, so they also see who triggered them. A public GitLab project can hide its pipelines from non-members. There, forge-pages would show a username that GitLab hides. Accepted.
- **Gitea run links.** Which run number old Gitea versions use in URLs is unconfirmed.
- **Renamed users.** The actor is stored as a name. Its link breaks when that person renames their account.
