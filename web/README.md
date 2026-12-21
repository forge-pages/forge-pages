# Web applications

In 0.5.0, visitors to [protected sites](../docs/guides/protection.md) use `/auth/viewer/` on the server’s public URL for password entry, **Continue with <forge>**, account switching, denial, retry and sign-out. Client-rendered Angular with standalone components, Spartan NG (Helm components in `src/libs/ui`) and Tailwind CSS. It follows the system light/dark theme and shows only forge-pages branding.

The Go server owns everything that matters for security: transactions, passwords, OAuth, authorization and sessions (`/auth/viewer/api/…`, contract in `libs/apitypes/viewer.go`). This app only calls those endpoints with Angular's `HttpClient` and the `X-Forge-Pages-CSRF` header, and keeps nothing in browser storage.

## Build and embedding

```sh
make web                      # pnpm install --frozen-lockfile && pnpm --filter web build
```

The production build goes to `server/internal/viewerui/dist/app` (git-ignored) with base href `/auth/viewer/`, and `go:embed` compiles it into `forge-pages-server`. `make build-server`, `make test`, `make e2e`, the Dockerfile and GoReleaser build it first. A server compiled without it still works, but answers the sign-in page with 503; `forge-pages-server version` then says `[no viewer UI]`.

Routes (`src/app/app.routes.ts`) must match `viewerui.Routes` in Go; only those paths fall back to `index.html`, and a Go test checks both lists agree. The page's Content-Security-Policy allows same-origin scripts only, so the build must not inline scripts (critical CSS inlining is off).

## Development

```sh
make run          # the Go server on :8080 (dev config)
make web-dev      # pnpm --filter web start: http://localhost:4200/auth/viewer/ with live reload
```

The dev server proxies `/auth/viewer/api` (and everything below it) to `:8080` (`proxy.conf.json`), with the Host header of `public_url`, so the Go server sees the same requests as from the embedded UI. Cookies don't depend on the port, so a sign-in started at a protected `*.pages.localhost:8080` site can be continued by replacing `localhost:8080` with `localhost:4200` in the `/auth/viewer/?tx=…` address. Forge sign-in always returns to `public_url`, so after the forge the flow continues in the embedded build on `:8080`.

## Tests

```sh
make test-web     # pnpm --filter web test (Vitest, jsdom)
```

Unit tests cover every view of the sign-in and sign-out pages against a fake API. The Go handler tests in `server/internal/viewerui` check the embedded build, caching and headers.

## Planned two-application workspace

The [management specification](../docs/spec/12-web-management.md) defines the target layout. Move this viewer into `projects/viewer` and add `projects/management` in the same Angular CLI workspace. Keep viewer routes, OAuth boundaries, system theme, CSP and the embedded asset contract intact. Share Lyra components, branding, theme primitives and generated [API types](../docs/spec/13-api-contract.md) through `libs/`. Each application supplies its own authentication configuration.

After migration, `make web-dev` serves management and `make web-dev-viewer` serves viewer login. Proxy the respective API and callback routes to `make run`. Build both with `make web`, run unit tests with `make test-web` and browser tests with `make e2e-web`. See the [implementation plan](../WEB_PLAN.md) for the transition.
