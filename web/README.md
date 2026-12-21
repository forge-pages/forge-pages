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

For a separate local dataset run `dev/dashboard-fixtures.sh` and follow the printed commands instead of starting the default dependencies. This uses the same ports. Sign in as Alice (admin), Bob (writer) or Carol (reader). The generated configuration under `.data/dashboard/` includes 105 empty projects, private repositories, pending preview overrides, an expiring session and an orphaned namespace. Rerunning the script replaces only its generated configuration. The Go seed code requires the `devseed` build tag.

## Contracts and builds

Change the [OpenAPI contract](../openapi/forge-pages.yaml) first. Use `make generate`, commit both generated clients and run `make check-generated`. Use the [management specification](../docs/spec/12-web-management.md) for shared component, theme and query conventions.

`make web` installs the locked workspace and checks both entry points in `server/internal/{managementui,viewerui}/dist/app`. Build before compiling with Go so both bundles are embedded. `make build-server`, Docker source builds and GoReleaser handle this automatically.

## Verification

```sh
make test-web
pnpm --filter web exec playwright install chromium
make e2e-web
make build-server
dev/check-web-release.sh
```

The release smoke test uses a throwaway data directory and two loopback ports starting at `WEB_CHECK_PORT` (default 18480). It checks the dashboard and deep links with default settings, then disables management and verifies that viewer sign-in remains available.
