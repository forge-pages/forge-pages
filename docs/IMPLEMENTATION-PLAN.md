# Implementation plan

How to get from the [spec](spec/README.md) to a v1.0 release. The local and production infrastructure follows the conventions of **poweruptime**, adapted to a single Go binary with SQLite:

- a root `compose-dev.yml` for dependencies
- component compose overlays
- an `infrastructure/` folder with `_base.yml` + `local.yml`/`prod.yml`, `versions.env` and a helper script
- shared `.run/` configurations
- tag-driven multi-arch releases and Renovate

## 1. Guiding principles

- **Vertical slices.** Every milestone ends with something you can run locally through a run configuration and see in a browser.
- **A fake forge first.** Almost every feature depends on a forge (OIDC, OAuth, permissions, comments). A small in-repo fake forge lets the whole system run offline, in tests and in local dev. Real forges (local Forgejo, github.com, gitlab.com) are added on top for end-to-end confidence.
- **One binary, few dependencies.** Pure-Go SQLite (no CGO) means a static binary and a distroless image.
- **Spec first.** If an implementation decision changes behaviour, update `docs/spec/` (and add an ADR if it qualifies) in the same PR.

## 2. Technology choices

| Concern     | Choice                                                                                                                                                 | Why                                                                                                 |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------- |
| Language    | Go (latest stable, pinned via `toolchain` in `go.mod`)                                                                                                 | Decided during design                                                                               |
| CLI         | `spf13/cobra` + `cobra/doc`                                                                                                                            | Subcommands, completions, and generates the `forge-pages(1)` man page that `git pages --help` needs |
| HTTP        | stdlib `net/http` (method + path patterns)                                                                                                             | No router dependency needed                                                                         |
| SQLite      | `modernc.org/sqlite`                                                                                                                                   | Pure Go → `CGO_ENABLED=0`, static binary                                                            |
| Queries     | `sqlc` + embedded SQL migrations (small runner, `schema_migrations` table)                                                                             | Type-safe queries and plain SQL                                                                     |
| OIDC        | `coreos/go-oidc/v3` (one verifier per configured issuer)                                                                                               | JWKS caching and key rotation handled                                                               |
| OAuth       | `golang.org/x/oauth2`                                                                                                                                  | Authorization code + PKCE **and** device flow (`DeviceAuth`)                                        |
| YAML        | `gopkg.in/yaml.v3` with `KnownFields(true)`                                                                                                            | Unknown keys in `forge-pages.yml` are errors                                                        |
| Logging     | `log/slog` (text in dev, JSON in prod)                                                                                                                 | stdlib                                                                                              |
| Lint/format | `golangci-lint`, `gofumpt`; Prettier for md/yaml/json (as in poweruptime)                                                                              |                                                                                                     |
| Releases    | GoReleaser (binaries, archives with man page, checksums, multi-arch images) triggered by tags; Changesets for versioning/changelog (as in poweruptime) | Same release habits as poweruptime                                                                  |
| Commits     | Conventional commits, checked by `dafnik/commitlint`                                                                                                   | As in poweruptime                                                                                   |

## 3. Repository layout

```
server/
  cmd/forge-pages-server/ main.go: the server binary (run, backup, healthcheck, version)
  Dockerfile            server image (distroless static, nonroot)
  sqlc.yaml             sqlc config for internal/store
  e2e/                  end-to-end tests (go test -tags e2e)
server/internal/
  config/               server config (yaml + FORGE_PAGES_* env + *_file)
  store/                SQLite open (WAL, busy_timeout, foreign_keys), migrations/, sqlc queries
  oidc/                 multi-issuer verifier, per-forge claim normalisation
  forge/                Forge interface + github/, gitlab/, forgejo/ (gitea reuses it), fake/
  auth/                 bearer dispatch: session | CI identity token | deploy token
  accounts/             accounts, invites, identities, sessions, encrypted forge tokens
  namespaces/           enable/disable, personal auto-enable, GitLab path refresh
  projects/             project creation, naming (naming/), bindings, production branch
  deploy/               upload streaming, safe extraction + limits, activation, retention, rollback
  serve/                host routing, path resolution, redirects, headers, SPA, 404
  domains/              custom domain DNS verification + recheck loop
  tlsask/               internal /tls/ask
  gc/                   preview TTL, retention, orphan directories, domain detaching
  api/                  /api/v1 handlers, error model
cli/
  cmd/forge-pages/      main.go: the CLI binary; argv[0]-agnostic (forge-pages, git-pages, fp)
  *.go                  cobra commands: CI (deploy) + human (login, project, …), man page gen
  internal/cienv/       CI detection & outputs (GitHub, Forgejo/Gitea, GitLab, Woodpecker, generic)
  internal/comment/     sticky preview comment per forge
  internal/tui/         terminal UI
  actions/deploy/       composite action (GitHub + Forgejo); mirrored to its own repo
  ci/gitlab/            GitLab CI/CD component (templates/deploy.yml); mirrored to gitlab.com
  install.sh            installer for release archives
  Dockerfile            CI image (alpine + sh + git + forge-pages)
libs/                   shared by server and CLI: apitypes/, apierr/, repoconfig/ (forge-pages.yml), fpenv/, version/
infrastructure/         production self-hosting (compose + Caddy + helper script); mirrored
dev/                    local dev configs & scripts (see §4); fakeforge/ (OIDC issuer, OAuth, API for dev & tests)
examples/               static-site/, spa/, redirects/: sample sites for dev and e2e
.run/                   GoLand run configurations (shared, committed)
compose-dev.yml         dependency containers for local dev
compose-server.yml      overlay: containerised forge-pages server (+ CLI runner)
Makefile                the same tasks as the run configs, for terminal users
.goreleaser.yaml, .changeset/, package.json (tooling only: changesets, prettier)
docs/                   spec/, adr/, IMPLEMENTATION-PLAN.md, guides/ (operator, forges, CI)
.github/                workflows/, DEVELOPER.md, CONTRIBUTING.md, renovate.json
```

## 4. Local development infrastructure

### 4.1 Mapping from poweruptime

| poweruptime                                                                   | forge-pages                                                                                                                | Notes                                                 |
| ----------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------- |
| `compose-dev.yml` (postgres, rabbitmq, apprise)                               | `compose-dev.yml` (caddy, fakeforge; profile `forgejo`: forgejo + runner; profile `gitlab`: gitlab-ce + runner)            | No database container: SQLite is a file in `./.data/` |
| `backend/compose.yml`, `web/compose.yml` overlays                             | `compose-server.yml` overlay (forge-pages server built from `server/Dockerfile`, plus a `cli` service under profile `cli`) | For the "Containerized" run config                    |
| `.run/*.run.xml` (IntelliJ)                                                   | `.run/*.run.xml` (GoLand / IntelliJ + Go plugin)                                                                           | See 4.5                                               |
| `infrastructure/{_base,local,prod}.yml`, `versions.env`, `.env.example`, `pu` | `infrastructure/{_base,local,prod}.yml`, `versions.env`, `.env.example`, `server.example.yml`, `Caddyfile`, `fp-infra`     | See §5                                                |
| `backend/HealthCheck.java` (distroless has no curl)                           | `forge-pages-server healthcheck` subcommand                                                                                | Same reason                                           |
| `package.json` scripts                                                        | `Makefile` targets (+ `package.json` for changesets/prettier only)                                                         |                                                       |
| `DEVELOPER.md`, `CONTRIBUTING.md`                                             | same                                                                                                                       |                                                       |

### 4.2 `compose-dev.yml`

```yaml
name: forge-pages-local-dev

services:
  forge-pages-caddy: # TLS for *.pages.localhost, on-demand gated by the server running on the host
    image: caddy:2 # pinned in versions.env-style comment for renovate
    ports: ['80:80', '443:443']
    volumes: ['./dev/Caddyfile:/etc/caddy/Caddyfile:ro', 'caddy-data:/data']
    extra_hosts: ['host.docker.internal:host-gateway']

  forge-pages-fakeforge: # OIDC issuer + OAuth (device & code) + forge API
    build: { context: ., dockerfile: dev/fakeforge.Dockerfile }
    ports: ['9000:9000']

  forgejo: # profile: forgejo — real Forgejo ≥ 15 with Actions + OIDC
    profiles: [forgejo]
    image: codeberg.org/forgejo/forgejo:15
    ports: ['3000:3000', '2222:22']
  forgejo-runner:
    profiles: [forgejo]
    image: code.forgejo.org/forgejo/runner:<pinned>
    # registered by dev/forgejo/setup.sh

  gitlab: # profile: gitlab — heavy (~4 GB RAM), for manual GitLab OAuth/CI testing only
    profiles: [gitlab]
    image: gitlab/gitlab-ce:<pinned>
  gitlab-runner:
    profiles: [gitlab]
    image: gitlab/gitlab-runner:<pinned>
```

`dev/Caddyfile` mirrors production but with local certificates:

```
{
	local_certs
	on_demand_tls { ask http://host.docker.internal:8081/tls/ask }
}
https:// {
	tls { on_demand }
	reverse_proxy host.docker.internal:8080
}
```

### 4.3 Local hostnames, configs and scripts

- **Base domain `pages.localhost`.** Browsers and curl resolve `*.localhost` to loopback, so `http://docs-acme.pages.localhost:8080` (direct) and `https://pr-1.docs-acme.pages.localhost` (via Caddy; run `caddy trust` once, or accept the warning) work without editing `/etc/hosts`. The CLI talks to `http://localhost:8080` directly.
- `dev/server.dev.yml`: server config for running on the host. Data in `./.data`, forges: `fakeforge` (`http://localhost:9000`), `localhost:3000` (Forgejo, issuer `http://localhost:3000/api/actions`).
- `dev/server.container.yml`: the same for the containerised server (forge URLs use compose service names). In this mode the CLI also runs in a container (`docker compose run --rm cli …`), so the token issuer URL and the server's view of it match.
- `dev/deploy.sh <dir> [pr-number] [repo] [ref]`: mints a CI identity token from the fake forge (`/mint?repo=acme/docs&ref=…`) and runs `go run ./cli/cmd/forge-pages deploy`. This makes the CI path testable without CI.
- `dev/forgejo/setup.sh`: idempotent seeding for the `forgejo` profile. It creates an admin, an OAuth app for forge-pages (callback `http://localhost:8080/auth/localhost:3000/callback`), org `acme`, repo `docs` from `examples/static-site` with a workflow using `enable-openid-connect: true`, and registers the runner.
- `.data/` and `dev/*.local.*` are git-ignored.

**fakeforge** (`dev/fakeforge`, also used as a library by Go tests):

- `/.well-known/openid-configuration`, `/jwks`, `/mint` (signs tokens with GitHub-, GitLab- or Forgejo-shaped claims, selectable by `?shape=`)
- OAuth: device flow and authorization code + PKCE with an auto-approve page that lets you pick a user
- API: users, orgs (with owner/member roles), repos (with read/write/admin permissions), PR comments (stored in memory, viewable at `/comments`)
- State is seeded from `dev/fakeforge.yml` (users `alice`/`bob`, org `acme`, repos `acme/docs`, `alice/blog`, …)

### 4.4 Seeding dev & test data (`devseed` build tag)

Administration only ever happens through the CLI on the admin's machine, talking to the API. There is no local admin command on the server. Dev, e2e and CI still need a pre-populated server (an admin, enabled namespaces) without clicking through a forge login every time. For that:

- `server/internal/devseed` is compiled **only** with `-tags devseed`. On startup it reads a `devseed:` section of the server config (accounts, linked fake-forge identities, enabled namespaces, invites) and upserts it into the database.
- The dev configs (`dev/server.dev.yml`, `dev/server.container.yml`), the e2e suite and the action self-test (`dev/server.self-test.yml`) use it. Run configurations and `make run` pass the tag.
- Release builds (GoReleaser, both images) never set the tag. If a `devseed:` section is present, a normal binary rejects the config with an error. A CI check asserts that `forge-pages version --json` of release artifacts reports `"devseed": false`.

### 4.5 Run configurations (`.run/`, committed)

| Name                                 | Type           | Does                                                                             |
| ------------------------------------ | -------------- | -------------------------------------------------------------------------------- |
| Dependency Containers                | Docker Compose | `compose-dev.yml` (caddy, fakeforge)                                             |
| Dependency Containers + Forgejo      | Docker Compose | `compose-dev.yml`, profile `forgejo`; then run `dev/forgejo/setup.sh` once       |
| Server                               | Go Application | `server --config dev/server.dev.yml`                                             |
| Server with dependencies             | Go Application | Server, with "Dependency Containers" as a before-launch task (as in poweruptime) |
| Containerized                        | Docker Compose | `compose-dev.yml` + `compose-server.yml`, `--build`                              |
| CLI: login (fake forge)              | Go Application | `login --server http://localhost:8080 --forge fakeforge`                         |
| CLI: deploy static-site (production) | Shell          | `dev/deploy.sh examples/static-site` → `http://docs-acme.pages.localhost:8080`   |
| CLI: deploy spa (preview #1)         | Shell          | `dev/deploy.sh examples/spa 1` → `http://pr-1.docs-acme.pages.localhost:8080`    |
| Fake forge                           | Go Application | `dev/fakeforge` on the host (for debugging it)                                   |
| Tests                                | Go Test        | `./...` with `-race`                                                             |
| E2E Tests                            | Go Test        | `./server/e2e/...`, tag `e2e`, before-launch "Dependency Containers + Forgejo"   |
| Generate (sqlc, man page)            | Shell          | `make generate`                                                                  |

`Makefile` targets offer the same: `dev-deps`, `dev-deps-forgejo`, `run`, `run-container`, `deploy-example`, `test`, `e2e`, `lint`, `generate`, `build`, `image`, `man`.

## 5. Production infrastructure (`infrastructure/`)

Mirrored to `github.com/forge-pages/docker-compose` by a workflow, as poweruptime's `infra-mirror.yml` does.

| File                 | Content                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `_base.yml`          | `forge-pages` (image `ghcr.io/forge-pages/forge-pages:${FORGE_PAGES_VERSION:?}`, volume `forge-pages-data:/data`, `server.yml` mounted read-only, `env_file: .env`, healthcheck) and `caddy` (`${CADDY_IMAGE:?}`, volumes `caddy-data`, `caddy-config`). Internal network between them; only Caddy is published.                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `prod.yml`           | Ports `80`, `443`, `443/udp`; `Caddyfile` with `email {$ACME_EMAIL}` and `on_demand_tls { ask http://forge-pages:8081/tls/ask }`, catch-all `https://` with `tls { on_demand }` → `reverse_proxy forge-pages:8080`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `local.yml`          | `local_certs`, base domain `pages.localhost`, for trying the production stack locally (`./fp-infra --local start`).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `versions.env`       | `CADDY_IMAGE="caddy:2.x.y" # renovate`, `FORGE_PAGES_VERSION="x.y.z"`. Renovate updates it with the same regex manager as poweruptime.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `.env.example`       | `PUBLIC_URL`, `BASE_DOMAIN`, `ACME_EMAIL`, `FORGE_PAGES_ENCRYPTION_KEY`, per-forge OAuth client IDs and secrets.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `server.example.yml` | Forge list and limits; secrets reference env vars.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `fp-infra`           | Helper script modelled on `pu`, with `--local` and `--dry-run`: `setup` (copy `.env`, generate the encryption key, prompt for the base domain, open the editor, check ports 80/443), `start`, `stop`, `restart`, `ps`, `logs`, `pull`, `update` (backup → checkout tag → pull → up), `backup` (`docker exec` → `forge-pages-server backup` _inside the server container_ → gpg-encrypted archive), `backup-verify`, `backup-restore`, `config`, `version`. After the first `start` it prints a reminder: _"Server is unclaimed. Run `git pages login --server <PUBLIC_URL>` from your machine now to become admin."_ It only manages the compose stack; it never administers forge-pages itself (that happens via the CLI and the API). |
| `README.md`          | Install, DNS (`pages.example.com` + `*.pages.example.com`), OAuth app setup per forge, update, backup/restore.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |

## 6. CI/CD for this repository

| Workflow      | Trigger                        | Jobs                                                                                                                                                                                                                                                                                             |
| ------------- | ------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `ci.yml`      | PR, push to `main`             | commitlint · prettier check · `golangci-lint` · `go test -race ./...` (unit + integration with fakeforge) · `sqlc diff` / generate check · **e2e** (compose-dev + `forgejo` profile, `go test -tags e2e`) · **action self-test** (below)                                                         |
| `release.yml` | tags `vx.y.z`, `vx.y.z-beta.n` | GoReleaser: binaries (linux/darwin/windows × amd64/arm64) + man page + checksums; images `forge-pages` and `forge-pages-cli`, multi-arch, to GHCR + Docker Hub; tags `x.y.z`/`latest` or `x.y.z-beta.n`/`x.y.z-beta`/`latest-beta` (as poweruptime); release notes from the Changesets changelog |
| `mirror.yml`  | push to `main` / release       | Mirror `infrastructure/` → docker-compose repo, `actions/deploy/` → action repo (move the `v1` tag on release; also mirrored to Codeberg), `ci/gitlab/` → gitlab.com component project                                                                                                           |
| `docs.yml`    | PR, push to `main`             | **Dogfooding**: deploy `docs/` (rendered) to a real forge-pages instance with the action, producing PR previews and comments                                                                                                                                                                     |
| Renovate      | schedule                       | gomod, github-actions, docker, `versions.env` regex manager; grouping rules as in poweruptime                                                                                                                                                                                                    |

**Action self-test** (real GitHub OIDC without external infrastructure): the job starts the freshly built server image as a background container, configured with GitHub's issuer and audience `http://localhost:8080`. The image is built with the `devseed` build tag, and `dev/server.self-test.yml` pre-enables the repo owner's namespace (see §4.4). The job then runs `./cli/actions/deploy` against `examples/static-site`, and asserts the content with curl and `Host: …` headers.

## 7. Milestones

Each milestone is a set of PRs that can be merged on their own. "Done when" is the acceptance check.

### M0: Foundations & dev infrastructure

- [x] Go module, `cmd/forge-pages` with cobra root, `version`, `healthcheck`, `server` (only `/healthz`). The binary works under any `argv[0]`.
- [x] Config loading: YAML + `FORGE_PAGES_*` env + `*_file`, validation with helpful errors.
- [x] Store: SQLite (WAL, `busy_timeout`, `foreign_keys`), migration runner, initial schema (all v1 tables), sqlc setup.
- [x] fakeforge v0: discovery, JWKS, `/mint`.
- [x] `Dockerfile` (distroless static nonroot, `HEALTHCHECK ["forge-pages","healthcheck"]`), `Dockerfile.cli`.
- [x] `compose-dev.yml`, `compose-server.yml`, `dev/` configs, `.run/` configs, `Makefile`.
- [x] `DEVELOPER.md`, `CONTRIBUTING.md`, Changesets + Prettier + commitlint, `ci.yml` (lint + test), Renovate.

**Done when** "Server with dependencies" starts the server, Caddy and the fake forge from a clean checkout, `/healthz` is green, and CI is green.

### M1: Deploy & serve (the core loop)

- [x] `oidc`: multi-issuer verification, the validation checklist from spec 8.3, claim normalisation for GitHub, GitLab, Forgejo and fake.
- [ ] **Capture real tokens** (claims only) from GitHub Actions, GitLab CI and Forgejo ≥ 15 as test fixtures. This settles the Forgejo owner-ID claim (`repository_owner_id` vs. parsing `sub`) and updates spec 3.2. _Status: Forgejo 15.0 captured (no ID claims at all; `sub` is `repo:<owner>/<repo>:ref:<ref>`; the server resolves the repository by path, see spec 7.3). GitHub and GitLab fixtures still to capture from real pipelines._
- [x] Namespace check (seeded via the `devseed` build tag in dev/e2e, see §4.4; via store helpers in Go tests).
- [x] Project auto-creation, naming (`<repo>-<owner-path>`, normalisation, 63-char hash, reserved names), first-deploy binding, `name:` clash error.
- [x] Deploy API: streaming multipart upload, safe extraction (no `..`/absolute/links/devices, size and count limits while streaming), staging → atomic activation, production retention, per-project deploy lock.
- [x] Repo config parsing (strict), stored per deployment; `name`/`domain` applied on production deploys only.
- [x] Serving: host routing (base / project / `pr-n` / 404), resolution order (redirects → file → dir index & slash redirect → clean URLs → SPA → custom 404 → built-in), header rules, ETag/Last-Modified/Range, `X-Robots-Tag` on previews.
- [x] CLI `deploy`: CI detection (GitHub, Forgejo/Gitea, GitLab, generic `FORGE_PAGES_ID_TOKEN`), tar.gz streaming, outputs (`GITHUB_OUTPUT`, job summary, GitLab dotenv).
- [x] Fuzz tests: archive extraction, path resolution, project-name normalisation.

**Done when** the "CLI: deploy static-site" run config makes `http://docs-acme.pages.localhost:8080` serve the example, and a table-driven serving test suite covers every rule in spec 4.5.

### M2: Accounts, login & namespaces

- [x] `forge` interface: OAuth (device flow where supported, browser + PKCE otherwise), current user, org/group admin check, repo permission lookup. Implementations for GitHub/GHES, GitLab, Forgejo/Gitea and fake.
- [x] Accounts: first-login admin plus the "unclaimed" warning loop, invites (create/list/revoke/redeem), multiple identities per account, sessions, forge tokens encrypted with AES-GCM (key file), token refresh.
- [x] Namespaces: personal auto-enable, org enable with owner/admin check, disable (admin or current forge admin, `--delete-projects`), daily GitLab path refresh job (spec 8.2).
- [x] Permission service with a 60-second cache; the matrix from spec 2.4.
- [x] Human commands: `login`/`logout`/`whoami`, `invite …`, `user …`, `namespace …`, `project list/show/set/delete`. Credentials stored with mode 0600.
- [x] Account removal revokes sessions and deploy tokens it created.

**Done when** login works against the fake forge (device + browser) and local Forgejo (browser). The e2e test covers: claim server → invite → second user logs in → enables org → deploys → org member without a pages account can't manage → member with an account and push access can.

### M3: Previews & PR integration

- [x] Preview rules: PR number from the token (GitHub, Forgejo) or the CLI (GitLab `merge_request_event`, deploy tokens). Previews never touch production.
- [x] `deploy --delete`, `preview list/delete`, TTL GC.
- [x] Sticky preview comment: GitHub, Forgejo/Gitea and GitLab notes (the token is optional; without it a warning is printed). Comment updated on deletion.
- [x] `actions/deploy` composite action (inputs/outputs from spec 7.2), GitLab CI/CD component (spec 7.4), example workflows for GitHub, Forgejo (`enable-openid-connect: true`) and GitLab.
- [x] e2e on local Forgejo: open PR → workflow deploys `pr-n` → comment appears → close PR → preview gone, comment updated.
- [ ] Action self-test workflow with real GitHub OIDC (§6). _Status: workflow and `ci/self-test.server.yml` written; first run happens on GitHub._

**Done when** the forge-pages docs are dogfooded on a real instance, with PR previews from GitHub and a Forgejo (e.g. Codeberg) mirror.

### M4: Custom domains, TLS & production stack

- [x] Domain claim from repo config (production only), DNS verification (CNAME, or TXT `_forge-pages.<domain>` + A/AAAA), periodic recheck, detach after 7 days failing, `domain status/recheck`, first verified project wins.
- [x] Internal listener with `/tls/ask` (base domain, existing project and preview hosts, verified domains).
- [x] `infrastructure/`: `_base.yml`, `prod.yml`, `local.yml`, `versions.env`, `.env.example`, `server.example.yml`, `Caddyfile`, `fp-infra` script, README.
- [x] `./fp-infra --local start` brings up the full production-shaped stack on `pages.localhost`.

**Done when**, on a fresh VPS, `./fp-infra setup && ./fp-infra start`, then claiming the server, deploying from GitHub, and adding a custom domain produces a valid certificate for production, previews and the custom domain.

### M5: Operational completeness

- [x] Deploy tokens: create (previews-only default, `--allow-production`, expiry), list, revoke, hashed storage; revoked on project delete and account removal.
- [x] `deployment list`, `rollback`.
- [x] `git pages doctor` (including a single-admin warning), `git pages alias install`, install script (`fp` symlink with conflict checks), man page in archives and the install script.
- [x] `forge-pages-server backup` (runs in the server container) + `fp-infra backup/backup-verify/backup-restore`.
- [ ] Generic CI (Woodpecker) documented and smoke-tested with a deploy token. _Status: documented; smoke test with a real Woodpecker pending._

**Done when** every v1 checkbox in [spec 9](spec/09-roadmap.md) is ticked.

### M6: Hardening & 1.0

- [ ] Security review against spec 8 (OIDC checklist, archive handling, cookie-free API, internal listener exposure), using the `security-review` skill plus manual review.
- [ ] Load test for static serving (e.g. `vegeta`) and large deploys (50k files, 500 MiB).
- [x] Guides: operator (install, DNS, backup, upgrade), forge setup (OAuth app per forge with callback URLs, device flow toggle on GitHub), CI per forge, troubleshooting (`doctor`).
- [ ] Release dry run with a `-beta` tag through the full pipeline (images, mirrors, action tag, GitLab component).

**Done when** `1.0.0` is tagged.

## 8. Testing strategy

| Layer            | Tooling                                         | Covers                                                                                              |
| ---------------- | ----------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| Unit             | `go test`, table-driven                         | Naming, claim normalisation, path resolution, redirect/header matching, permission matrix           |
| Fuzz             | `go test -fuzz`                                 | Archive extraction, URL path resolution, repo config parsing                                        |
| Integration      | `httptest` + in-process fakeforge + temp SQLite | API flows: deploy, login, invites, namespaces, previews, tokens, domains (with a fake DNS resolver) |
| E2E (local/CI)   | compose-dev + Forgejo profile, `-tags e2e`      | Real Forgejo OIDC + runner + PR lifecycle + comments, through Caddy                                 |
| E2E (GitHub)     | action self-test workflow                       | Real GitHub OIDC + composite action                                                                 |
| Manual checklist | per release                                     | gitlab.com (component, MR widget, notes), GHES if available, custom domain on a VPS                 |

## 9. Decisions made during planning

1. **No server-side admin tooling.** Nothing is installed on the server host apart from the containers. All administration goes through `git pages …` on the admin's machine via the API. `fp-infra` only manages the compose stack. Dev and test seeding uses the `devseed` build tag (§4.4), which never ships.
   - _Consequence_: if every admin loses access to their forge account, there's no recovery path short of editing the SQLite file by hand. Mitigation: encourage at least two admins (`git pages doctor` warns when you're the only admin).
2. **Separate CI image `forge-pages-cli`** (spec 6.1). GitLab needs a shell in the job image.
3. **`forge-pages-server healthcheck`** for the container `HEALTHCHECK`. `forge-pages-server backup` runs inside the server container, called by `./fp-infra backup`.
4. **Helper script name: `./fp-infra`.**
