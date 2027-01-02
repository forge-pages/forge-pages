# Web applications

The Angular CLI workspace builds two applications into the Go server. Management starts at `/` on the public URL. Viewer authentication at `/auth/viewer/` controls access to protected sites independently of management. Go owns authentication, OAuth callbacks, credentials, authorization and session changes.

## Local development

Run from the repository root. Start the server and each live-reload application in separate terminals.

```sh
make dev-deps
make run
make web-dev          # management on :4200
make web-dev-viewer   # viewer on :4201
```

Use the embedded build on `http://localhost:8080` to test full OAuth round trips. Both clients use the configured public callback. Keep browser-management and viewer credentials separate. Verify new deep links against the Go route allowlists. Avoid inline scripts so the production content security policy remains effective.

For a separate local dataset run `dev/dashboard-fixtures.sh` and follow the printed commands instead of starting the default dependencies. This uses the same ports. Sign in as Alice (instance admin), Bob (writer), Carol (co-owner of acme, so admin of its projects) or Dave (no longer an owner of globex). The generated configuration under `.data/dashboard/` includes 105 empty projects, private repositories, pending preview overrides, an expiring session and an orphaned namespace. Rerunning the script replaces only its generated configuration. The Go seed code requires the `devseed` build tag.

## Contracts and builds

Change the [OpenAPI contract](../openapi/forge-pages.yaml) first. Use `make generate`, commit both generated clients and run `make check-generated`. Use the [management specification](../docs/spec/12-web-management.md) for shared component, theme and query conventions.

Management pages live in `projects/management/src/features`, one lazy route each, and own their queries. `core` holds what they share: `Server` reads and writes the API, `Session` knows who is signed in, and there is one service each for confirmations, notices, one-time secrets and focus. Every write names the queries it `changes`, by the start of their keys. Use `fp-text-field` for form inputs (Login and the confirmation dialog use a plain `hlmInput`, which keeps Signal Forms out of the initial bundle) and `[fpCopy]` for copy buttons. Colors for both applications belong in `libs/theme`.

Use Lucide icons by name, without `provideIcons`: `<ng-icon name="lucidePlus" />`. [ng-icons-manager](https://github.com/Dafnik/dfts-common/tree/main/libs/ng-icons-manager) copies the ones the applications name to `projects/<app>/public/icons` (not committed), `check-icons.mjs` combines them in `all.json` and `libs/icons/loader.ts` loads that file from `icons/`. It falls back to an icon's own file, which `pnpm start` needs for icons added while it runs. It only finds names written directly in `<ng-icon name="…">`. List any other, such as `<fp-empty icon="…">` or `[name]="…"`, in a comment next to its use: `// i(lucideRocket)`, or `<!-- i(lucideRocket) -->` in a template file. The build fails when one is missing. When an icon changes in place, write one `<ng-icon>` per state with `@if` instead of changing its `[name]`: `NgIcon` shows whichever file arrives last. Spartan components in `libs/ui` keep registering their own icons.

`make web` installs the locked workspace and checks both entry points in `server/internal/{managementui,viewerui}/dist/app`. Build before compiling with Go so both bundles are embedded. `make build-server`, Docker source builds and GoReleaser handle this automatically.

## Verification

```sh
make test-web
pnpm --filter web exec playwright install chromium
make e2e-web
make build-server
dev/check-web-release.sh
```

Playwright runs the critical journeys against the embedded build with fakeforge, including axe WCAG 2.2 AA checks, keyboard and focus behavior, reduced motion and the disabled dashboard. The playwright config forbids `test.only` in CI and the CI job uploads `web/test-results` when it fails. Screenshot comparisons cover login, empty and populated project lists, a confirmation dialog, project overview, saved and unsaved settings, previews, managed certificates and accounts at desktop and mobile widths in light and dark themes. Screens with one-time credentials are never captured. Baselines live in `e2e/baselines/<platform>`. `accessibility.spec.ts` visits every dashboard page at 1400 and 320 pixels in both themes, plus 900 pixels in light mode and 1100 pixels in dark mode. Add new pages to its list. A table cell needs a `data-label` with its column, which stacked rows show on narrow screens.

Tools can't judge how a page sounds. Before a release with larger interface changes, go through these with VoiceOver or NVDA: sign in, find a project with the search and the quick navigation, sort and page a list, change access including a rejected password, create a token and save the credentials, and delete a project. Listen for the page title after each navigation, for the result or error of every action, and for the column of each table value on a narrow screen.

Each test starts its own server from `server/internal/server` (`TestPlaywright`); `test.use({ mode })` picks the data. `enabled` is an unclaimed instance and `disabled` has the dashboard off. `password`, `private` and `domains` add a protected or custom-domain docs site. `variety` (`varietySetup` in `fixture_test.go`) is a lived-in dashboard for permission, warning and list journeys. Everyone signs in through fakeforge:

- alice: instance admin and member of fakeforge/acme. bob: writes docs and administers spa. carol: owns acme and globex on the forge (so she administers docs too) and is a member of both. dave: reads the public docs repository and joined fakeforge/globex as an owner, but has since lost the role (⚠ no longer owner).
- Namespaces: fakeforge/acme has two members, so an admin can remove one; fakeforge/initech is orphaned. gitlab.example/acme, `acme/web team` and `acme/web team/ops` are display-only nested groups whose projects, handbook and runbook, only admins see.
- Projects: docs has a production password (`correct horse battery`), private previews, two production deployments (the second with files for the file viewer), previews 3 and 4, a pending override for preview 7 and one token. spa is private, blog public, and demo-001 to demo-060 have no deployments.
- 30 open invites, an alice CLI session that expires within the hour, and managed TLS with four certificates: a failed docs preview wildcard, a pending custom domain, a custom domain with a renewal error and a ready base wildcard.

CI runs the suite in the pinned Playwright image. Regenerate Linux baselines in the same image (Docker on any host, emulated amd64 on Apple silicon) after an intended visual change, review the images and commit them. Fonts differ between hosts, so on Linux outside that image compare with `e2e:linux` rather than `make e2e-web`. Update the macOS baselines locally the same way.

```sh
pnpm --filter web e2e:linux --update-snapshots   # web/e2e/baselines/linux
pnpm --filter web exec playwright test --update-snapshots   # after make web; web/e2e/baselines/darwin
```

`pnpm --filter web e2e:dev` checks the live-reload OAuth round trip. It starts fakeforge, a devseed server and `ng serve` on the `make run` and `make web-dev` ports with a separate data directory under `test-results/`, so stop those first.

The release smoke test uses a throwaway data directory and two loopback ports starting at `WEB_CHECK_PORT` (default 18480). It checks the dashboard and deep links with default settings, then disables management and verifies that viewer sign-in remains available.
