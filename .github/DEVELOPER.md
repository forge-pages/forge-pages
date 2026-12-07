# Developer guide

## Requirements

- Go (version from `go.mod`), Docker with Compose v2
- Optional: [`sqlc`](https://docs.sqlc.dev) (`make generate`), [`golangci-lint`](https://golangci-lint.run) v2, pnpm (Prettier, Changesets)
- GoLand / IntelliJ with the Go plugin picks up the shared run configurations in `.run/`

## Layout

| Path                                                     | Contents                                                                                                                                                                                            |
| -------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server/`                                                | The server: `cmd/forge-pages-server`, its packages in `server/internal/…`, `Dockerfile`, `sqlc.yaml`, `e2e/` (`-tags e2e`)                                                                          |
| `cli/`                                                   | The CLI: `cmd/forge-pages` (works as `forge-pages`, `git pages`, `fp`), commands, `internal/` (TUI, CI detection, comments), `Dockerfile`, `install.sh`, the GitHub Action and the GitLab component |
| `libs/`                                                  | Shared by both: API wire types, API errors, repo config (`forge-pages.yml`), env lookup, version                                                                                                    |
| `dev/`                                                   | Dev server configs, Caddyfile, `deploy.sh`, Forgejo seeding, and `fakeforge/` (OIDC issuer, OAuth, forge API for dev/tests)                                                                         |
| `examples/`                                              | Sample sites and CI workflows                                                                                                                                                                       |
| `cli/actions/deploy`, `cli/ci/gitlab`, `infrastructure/` | Mirrored to their own repositories on release                                                                                                                                                       |

The server and the CLI only talk over the HTTP API. `server/internal` and `cli/internal` can't import each other (Go's `internal` rule); anything both need goes in `libs/`. The server's integration tests drive the CLI in-process through the public `cli` package.

## Local development

```sh
make dev-deps        # caddy + fakeforge (run config "Dependency Containers")
make run             # server on :8080 / internal :8081 (run config "Server")
make deploy-example  # → http://docs-acme.pages.localhost:8080
make deploy-preview  # → http://pr-1.docs-acme.pages.localhost:8080
```

`*.localhost` resolves to loopback everywhere, so no `/etc/hosts` changes are needed. Through Caddy the same hosts work on `https://` (run `caddy trust` once, or accept the warning).

- **Dev data** lives in `./.data` (git-ignored), shared by `make run` and `make run-container`. Delete it to start fresh. Run only one server at a time.
- **Seeding**: the dev configs contain a `devseed:` section (accounts, fake-forge identities, enabled namespaces). It's only applied by binaries built with `-tags devseed`; release builds reject it. Run configs and `make run` set the tag.
- **CI without CI**: `dev/deploy.sh <dir> [pr] [repo] [ref]` mints a CI identity token from the fake forge (`SHAPE=github|gitlab|forgejo`) and runs `forge-pages deploy`.
- **Login**: run config "CLI: login (fake forge)", or `go run ./cli/cmd/forge-pages login --server http://localhost:8080 --forge fakeforge`. The fake forge's approve page lets you pick a user (`alice`, `bob`, …, see `dev/fakeforge.yml`). Preview comments it receives are listed at http://localhost:9000/comments.
- **Containerised**: `make run-container` (run config "Containerized") runs the server from `server/Dockerfile`; use `CONTAINER=1 dev/deploy.sh …` so the CLI also runs in a container.

### Real forges

- **Forgejo**: `make dev-deps-forgejo` starts Forgejo 15 with a runner on http://localhost:3000 and runs `dev/forgejo/setup.sh` (users `alice`/`bob`, org `acme`, repo `acme/docs` with a pages workflow, OAuth app credentials in `dev/forgejo.local.env`). Source that file before starting the server to log in with Forgejo. Job containers use host networking (Docker Desktop: enable it under _Settings → Resources → Network_).
- **GitLab**: `docker compose -f compose-dev.yml --profile gitlab up -d` (needs ~4 GB RAM) for manual OAuth/CI testing on http://localhost:8929.

## Tests

```sh
make test   # go test -race ./... (unit + integration against an in-process fakeforge)
make fuzz   # each fuzz target for FUZZTIME (default 30s)
make e2e    # needs make dev-deps-forgejo
make lint   # golangci-lint + prettier
```

Integration tests use `httptest`, the fake forge as a library and a temp SQLite database; they need no containers.

## Code generation

`make generate` runs `sqlc generate -f server/sqlc.yaml` (queries in `server/internal/store`) and regenerates the man pages. Commit generated code; CI fails on drift (`sqlc diff`).

## Releases

1. Every user-visible change ships with a changeset (`pnpm changeset`).
2. To release from a clean `main`, run `pnpm release:beta` (`x.y.z-beta.n`) or `pnpm release` (`x.y.z`). Both update `CHANGELOG.md`, `package.json`, and the Forge Pages image pin in `infrastructure/versions.env`, then commit `chore(release): <version>` and create the tag `v<version>`. Push both with `git push --atomic origin main v<version>`. `release:beta` enters Changesets' beta pre mode (`.changeset/pre.json`, committed) and stays in it, so the next `release:beta` makes `beta.1`. `release` exits beta mode and releases everything since the last stable version.
3. `release.yml` builds the archives and multi-architecture GHCR images, then checks that the server image starts. Docker Hub publishing requires both Docker Hub repository secrets.
4. Configure `MIRROR_GITHUB_TOKEN` with Contents write access to `forge-pages/action` and `forge-pages/docker-compose`. `mirror.yml` updates their branches on pushes to `main` and tags them after a release. You can also run it manually from `main`.
5. To enable external mirrors later, set `MIRROR_CODEBERG_REPOSITORY` and `MIRROR_CODEBERG_USERNAME` with the `MIRROR_CODEBERG_TOKEN` secret, or `MIRROR_GITLAB_PROJECT` with the `MIRROR_GITLAB_TOKEN` secret. Configure destinations you administer with the intended visibility.
