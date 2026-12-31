# Deployment file viewer implementation plan

**Status: implemented.** The baseline is 0.8.0. The checkboxes track implementation and verification.

forge-pages shows how many files a deployment has and how large they are, but not which ones. This plan lets people browse the files of every retained deployment, preview text and images, and download single files from the dashboard, the CLI and the TUI.

[Deployments](docs/spec/03-deployments.md) · [Security](docs/spec/08-security.md) · [Web management](docs/spec/12-web-management.md) · [CLI and TUI](docs/spec/06-cli-and-api.md) · [API contract](docs/spec/13-api-contract.md)

## Decisions

| Question                        | Decision                                                                                                                                                     |
| ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Who can view files?             | Accounts with **write** permission on the repository. Server admins count as repository admins, as in the rest of management.                                |
| Do previews keep older uploads? | **No.** Retention stays as it is: the newest 3 production deployments (`production.keep_deployments`), always including the active one, and one per preview. |
| Which clients?                  | Dashboard, CLI and TUI, in the same release.                                                                                                                 |

## Design

**Write, not read.** A public repository gives any account with an identity on that forge read permission. With read access alone, the viewer would bypass `password` and `private` policies and expose files of inactive deployments, which no site serves any more. The viewer doesn't consult the access policy. A writer can therefore read a password-protected environment without its password, and a server admin can read any deployment.

**Site files are untrusted.** The API shares its origin with the dashboard, so a file must never run there. File content is always a download with a neutral type. The dashboard fetches it and shows it as text or as an image. It never renders HTML.

**No new state.** The files are already in `data/deployments/<id>`. There is no migration, index or cache, and retention, backup and restore don't change.

### API

Both operations need a management session (cookie or bearer) and write permission. CI identity and project tokens are refused.

```yaml
GET /projects/{p}/deployments/{id}/files?path=assets&page=1 # one folder, a normal list
GET /projects/{p}/deployments/{id}/files/content?path=assets/app.js # the bytes of one file

DeploymentFile: { name, path, type: file | directory, size } # size on files only
Capabilities.view_files: # on a deployment
Deployment.site_url: # on the detail of an active deployment
```

- `path` is a query parameter because it contains slashes, like `namespace` elsewhere. It is relative, and empty means the root.
- Listing follows [ADR-0016](docs/adr/0016-pagination.md). Sort by `name` (default) or `size`. In the default order, folders come first. `q` searches names in this folder only.
- Validate `path` with the rules of `deploy.CleanEntryName`, then open it through `os.OpenRoot`. Use `Lstat` and accept only regular files and directories, as site serving does.
- Content supports `Range`, so a client can read the start of a large file.
- Add these error codes: `invalid_path` (400, already exists for uploads), `file_not_found` (404) and `not_a_directory` or `not_a_file` (400).

Content responses always have these headers, whatever the file is:

| Header                    | Value                                            |
| ------------------------- | ------------------------------------------------ |
| `Content-Type`            | `application/octet-stream`                       |
| `Content-Disposition`     | `attachment`, with an escaped file name          |
| `X-Content-Type-Options`  | `nosniff`                                        |
| `Content-Security-Policy` | `sandbox; default-src 'none'`                    |
| `Cache-Control`           | `no-store`, as on the rest of the management API |

The repo config's own headers and redirects don't apply.

## 1. Server

- [x] Add both operations, `DeploymentFile`, `Capabilities.view_files`, `Deployment.site_url` and the error codes to `openapi/forge-pages.yaml`, with examples. Run `make generate`.
- [x] Add the handlers in `server/internal/api/files.go`. Share the lookup in `getDeployment`, which checks that the deployment belongs to the project.
- [x] Require `forge.Write` in both handlers. Set `view_files` in `deploymentFor` with the same condition.
- [x] Fill `site_url` for active deployments: `ProductionURLOf` for production, `EnvironmentURL` for a preview.
- [x] A deployment can be removed during a request. Answer `deployment_not_found` when its row is gone. A missing directory with an existing row is a logged `500`.
- [x] Test:
  - permissions: read gives 403, write works, no access gives 404, machine tokens are refused, and another project's deployment ID gives 404
  - paths: `..`, absolute, backslash, NUL, a symlink planted in the directory, a file used as a folder and the reverse
  - content: HTML and SVG get the fixed headers, ranges, an empty file, names with quotes, line breaks and Unicode
  - environments: active, inactive and preview deployments, `password` and `private` policies, and a deployment removed by retention

**Exit**: a writer can list and download every file of a retained deployment. Nobody else can, and no response renders on the management origin.

## 2. Dashboard

Build with Spartan components and SimUI compositions only ([ADR-0017](docs/adr/0017-frontend-architecture.md)).

- [x] Add the page `/projects/:project/deployments/:id/files`. Add it to the Angular routes, the Go route pattern in `managementui/ui.go`, the breadcrumb labels and both route tests.
- [x] Add **Browse files** to the deployment detail when `view_files` is set. Without it, opening the page directly shows the permission error.
- [x] Show a folder table with name and size, and the current path as links to each parent. Reuse `fp-list` for paging, sorting and search.
- [x] Keep the folder in `path` and the open file in `file`, so links, reload and Back work. Changing folder resets page and search. `listing()` needs a small change for this: its `clear()` drops unknown parameters, which would jump to the root, and `path` must not count as a filter.
- [x] Show the open file with its name, size, **Download** and, on active deployments, **Open on site**. That link leads to the public address, where redirects and access rules apply.

| File                                 | Shown as                                                                                          |
| ------------------------------------ | ------------------------------------------------------------------------------------------------- |
| Text, including HTML and SVG source  | Plain text in a scrollable block. The first 1 MiB, with a note when there is more                 |
| PNG, JPEG, GIF, WebP, AVIF, ICO, SVG | An `<img>` with a `data:` URL up to 5 MiB, which the current CSP allows. SVG can switch to source |
| Anything else, or a larger image     | Name, size and Download                                                                           |

- [x] Request the first part with `Range` and decide from the bytes: a NUL byte or invalid UTF-8 means binary. Allow for a character cut off at the end of the range. Use `HttpClient` directly for content, since the typed client covers JSON.
- [x] When the deployment no longer exists, say that a newer deployment may have replaced it and link to the project's deployments.
- [x] Vitest: file type detection, truncation and path links. Playwright: browsing, deep links, Back, a script in HTML and SVG that must not run, download, no permission, a removed deployment, 320 pixels, both themes and axe.

**Exit**: a writer can find and read a file on desktop and mobile without downloading it.

## 3. CLI and TUI

| Command                                                         | Result                                                          |
| --------------------------------------------------------------- | --------------------------------------------------------------- |
| `git pages deployment files <project> <id> [path]`              | Lists one folder, with the usual list flags and `--json`        |
| `git pages deployment download <project> <id> <file> [-o <to>]` | Saves one file under its own name, or writes to stdout (`-o -`) |

- [x] Add both commands. `download` refuses to overwrite an existing file without `--force` and leaves no partial file after a failure.
- [x] Stream downloads in `cli/internal/api`. Normal calls stop at 16 MiB and 60 seconds, and a site file can have 100 MiB or more.
- [x] TUI: open a Files screen from the deployment details. `enter` opens a folder and `esc` returns to its parent. An action on a file downloads it to the current directory and shows where it was saved.
- [x] Print names through `format.Printable`, because the deployer chooses them.
- [x] Explain an older server that doesn't know these operations instead of showing a bare 404.
- [x] Test both commands, the TUI screens, hostile names, a large download and an interrupted one.

**Exit**: everything the viewer offers except the preview is available from the terminal.

## 4. Documentation and release

- [x] Add ADR-0020: why viewing needs write permission and why content is always a download.
- [x] Update specs 3 (retained files can be browsed), 6 (commands and keys), 8 (untrusted content on the management origin), 11 (writers and server admins bypass viewer policies here), 12 (route and page) and 13 (operations).
- [x] Update the management guide. State there what happens to earlier deployments of production and of a preview.
- [x] Add a `minor` changeset.
- [x] Run `make generate check-generated lint test test-web e2e-web`.
- [x] Browse a deployment with many files in one folder and check that it stays responsive. Measured on a test server with 49 000 files: 0.13 seconds per page, and about a minute for all pages in the CLI. No cache needed.

## Delivery

Phase 1 comes first. Phases 2 and 3 depend on it and are independent of each other. Suggested pull requests: 1, then 2, then 3 with 4. Release them together.

## Risks

- **Secrets in old deployments.** A file uploaded by mistake stays visible to writers until retention removes the deployment. It is on disk today too, but becomes easier to find.
- **File names that aren't valid UTF-8.** JSON can't carry them, so they may be listed with replacement characters and fail to open. Accepted.
- **Very large folders.** Each page reads and sorts the whole folder, up to the limit of 50 000 entries. Add a cache only if the check in phase 4 shows a problem.

## Not included

Recursive search, syntax highlighting, comparing two deployments, downloading a whole deployment, editing files, and showing the stored repo config. Each can follow without changing this design.
