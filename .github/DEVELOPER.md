# Developer guide

## Requirements

- Go (version from `go.mod`), Docker with Compose v2
- `jq` (dev scripts), Node (version in `.node-version`) and pnpm: Prettier, Changesets and the viewer UI in `web/`, which `make run`, `make test` and `make build-server` build first
- [`golangci-lint`](https://golangci-lint.run) and [`sqlc`](https://docs.sqlc.dev) need no install: they're pinned in `tools/go.mod` (a separate module, so their dependencies never affect the product's) and run with `go tool -modfile=tools/go.mod …` through `make lint` / `make generate`
- GoLand / IntelliJ with the Go plugin picks up the shared run configurations in `.run/`

## Layout

| Path                                                     | Contents                                                                                                                                                                                                                                                                                                 |
| -------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server/`                                                | The server: `cmd/forge-pages-server`, its packages in `server/internal/…`, `Dockerfile` (source builds and GoReleaser), `sqlc.yaml`, `e2e/` (`-tags e2e`)                                                                                                                                                |
| `cli/`                                                   | The CLI: `cmd/forge-pages` (works as `forge-pages`, `git pages`, `fp`), commands, `internal/` (TUI, CI detection, comments), `Dockerfile`, the GitHub Action (with `install.sh`, the release installer) and the GitLab component                                                                         |
| `libs/`                                                  | Shared by both: API wire types, API errors, repo config (`forge-pages.yml`), env lookup, version                                                                                                                                                                                                         |
| `web/`                                                   | The viewer sign-in UI (Angular, Spartan NG, Tailwind) served under `/auth/viewer/`; `make web` builds it into `server/internal/viewerui/dist/app`, which the server embeds                                                                                                                               |
| `dev/`                                                   | Dev server config (`server.yml`), Caddyfile, `deploy.sh`, `render-docs.sh`, Forgejo seeding, `fakeforge/` (OIDC issuer, OAuth, forge API for dev/tests; seed data in `seed.yml`), `cdp/` (a minimal Chrome DevTools Protocol client for the browser tests) and `infratest/` (tests of `infrastructure/`) |
| `examples/`                                              | Sample sites and CI workflows                                                                                                                                                                                                                                                                            |
| `cli/actions/deploy`, `cli/ci/gitlab`, `infrastructure/` | Mirrored to their own repositories on release                                                                                                                                                                                                                                                            |

The server and the CLI only talk over the HTTP API. `server/internal` and `cli/internal` can't import each other (Go's `internal` rule); anything both need goes in `libs/`. The server's integration tests drive the CLI in-process through the public `cli` package.

## Local development

```sh
make dev-deps        # caddy + fakeforge (run config "Dependency Containers")
make run             # server on :8080 / internal :8081 (run config "Server")
make deploy-example  # → http://docs.pages.localhost:8080
make deploy-preview  # → http://pr-1.docs.pages.localhost:8080
```

`*.localhost` resolves to loopback everywhere, so no `/etc/hosts` changes are needed. Through Caddy the same hosts work on `https://` (run `caddy trust` once, or accept the warning). It listens on loopback only and makes certificates for any `.localhost` name, whether or not the project exists. Local servers use plain HTTP and need no Porkbun credentials.

- **Dev data** lives in `./.data` (git-ignored), shared by `make run` and `make run-container`. `make clean-data` deletes it (`make clean` keeps it). Run only one server at a time.
- **Seeding**: the dev configs contain a `devseed:` section (accounts, fake-forge identities, enabled namespaces). It's only applied by binaries built with `-tags devseed`; release builds reject it. Run configs and `make run` set the tag.
- **CI without CI**: `dev/deploy.sh <dir> [pr] [repo] [ref]` mints a CI identity token from the fake forge (`SHAPE=github|gitlab|forgejo`) and runs `forge-pages deploy`.
- **Login**: run config "CLI: login (fake forge)", or `go run ./cli/cmd/forge-pages login --server http://localhost:8080 --forge fakeforge`. The fake forge's approve page lets you pick a user (`alice`, `bob`, …, see `dev/fakeforge/seed.yml`). Preview comments it receives are listed at http://localhost:9000/comments.
- **Containerised**: `make run-container` (run config "Containerized") runs the server from `server/Dockerfile` with the same `dev/server.yml`; `compose-server.yml` adapts it through environment variables (`${VAR:-default}` in the file, `FORGE_PAGES_<PATH>` overrides). Use `CONTAINER=1 dev/deploy.sh …` so the CLI also runs in a container.

### Real forges

- **Forgejo**: `make dev-deps-forgejo` starts Forgejo 15 on http://localhost:3000 and runs `dev/forgejo/setup.sh` (users `alice`/`bob`, org `acme`, repo `acme/docs` with a pages workflow, OAuth app credentials in `dev/forgejo.local.env`, and the Actions runner, which has its own compose profile `forgejo-runner` because it needs that registration). `make run` and `make e2e` load the env file when it exists. Job containers use host networking (Docker Desktop: enable it under _Settings → Resources → Network_).
- **GitLab**: `docker compose -f compose-dev.yml --profile gitlab up -d` (needs ~4 GB RAM) for manual OAuth/CI testing on http://localhost:8929.

## Tests

```sh
make test   # builds the viewer UI, then go test -race ./..., with and without -tags devseed (in-process fakeforge)
make test-web  # the viewer UI's unit tests (Vitest)
make fuzz   # each fuzz target for FUZZTIME (default 30s)
make test-acme  # only the certificate tests: local ACME server, DNS and Porkbun fakes; part of make test
make e2e    # needs make dev-deps-forgejo; E2E_REQUIRE=1 (as in CI) fails instead of skipping
make lint   # golangci-lint + prettier
```

Integration tests use `httptest`, the fake forge as a library and a temp SQLite database; they need no containers. The viewer sign-in tests (`server/internal/server/browser_test.go`) drive a headless Chrome or Chromium through `dev/cdp` against the embedded UI; they skip without a browser (`FORGE_PAGES_CHROME` picks one) or in `-short` mode, and `BROWSER_REQUIRE=1` (CI) fails instead. `dev/infratest` runs `fp-infra` against a simulated Docker and is skipped without the `docker compose` CLI. The `.run/` configurations and the CI workflow call the same `make` targets, so a green `make test lint check-generated` locally means the same checks as CI.

## Code generation

`make generate` runs `sqlc generate -f server/sqlc.yaml` (queries in `server/internal/store`) and regenerates the man pages. Commit generated code; CI fails on drift (`make check-generated`).

## Releases

1. Every user-visible change ships with a changeset (`pnpm changeset`).
2. To release from a clean `main`, run `pnpm release:beta` (`x.y.z-beta.n`) or `pnpm release` (`x.y.z`). Both update `CHANGELOG.md`, `package.json`, the Forge Pages image pin in `infrastructure/versions.env`, and the GitLab component version in the docs and examples, then commit `chore(release): <version>` and create the tag `v<version>`. Push both with `git push --atomic origin main v<version>`. `release:beta` enters Changesets' beta pre mode (`.changeset/pre.json`, committed) and stays in it, so the next `release:beta` makes `beta.1`. `release` exits beta mode and releases everything since the last stable version.
3. `release.yml` builds the archives and multi-architecture GHCR images (from the same `server/Dockerfile` and `cli/Dockerfile` as local builds, with `BINARY=prebuilt`), then checks that the server image starts. Images are published to GHCR only.
4. Configure `MIRROR_GITHUB_TOKEN` with Contents write access to `forge-pages/action` and `forge-pages/docker-compose`. `mirror.yml` updates their branches on pushes to `main` and tags them after a release. You can also run it manually from `main`.
5. To enable external mirrors later, set `MIRROR_CODEBERG_REPOSITORY` and `MIRROR_CODEBERG_USERNAME` with the `MIRROR_CODEBERG_TOKEN` secret, or `MIRROR_GITLAB_PROJECT` with the `MIRROR_GITLAB_TOKEN` secret. Configure destinations you administer with the intended visibility.
