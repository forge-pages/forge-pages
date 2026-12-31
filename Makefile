# Developer and CI tasks. The .run/ configurations and .github/workflows call these targets.
# `make help` lists them.
SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG     := github.com/forge-pages/forge-pages
# The one place outside .goreleaser.yaml that knows the version flags; image builds get them as a build arg.
LDFLAGS := -s -w -X $(PKG)/libs/version.Version=$(VERSION) \
           -X $(PKG)/libs/version.Commit=$(COMMIT) -X $(PKG)/libs/version.Date=$(DATE)
DEV_TAGS := devseed
# Build tags for `make image` (the CI action self-test sets devseed). Never set for releases.
IMAGE_TAGS ?=
SERVER_IMAGE ?= forge-pages:dev
CLI_IMAGE ?= forge-pages-cli:dev

DEV_CONFIG := dev/server.yml
# Written by dev/forgejo/setup.sh; loaded by `run` and `e2e` when present (Forgejo OAuth app).
FORGEJO_ENV := dev/forgejo.local.env
LOAD_FORGEJO_ENV := set -a; if [[ -f $(FORGEJO_ENV) ]]; then . ./$(FORGEJO_ENV); fi; set +a;

COMPOSE_DEV := docker compose -f compose-dev.yml
COMPOSE_ALL := docker compose -f compose-dev.yml -f compose-server.yml
# golangci-lint and sqlc are pinned in tools/go.mod, apart from the product's dependencies.
TOOL := go tool -modfile=tools/go.mod
FUZZTIME ?= 30s

.PHONY: help dev-deps dev-deps-forgejo dev-down run run-container web-dev web-dev-viewer e2e-web fakeforge deploy-example deploy-preview \
        test test-acme test-web e2e fuzz lint lint-go format-check fmt generate check-generated sqlc man \
        web-deps web build build-cli build-server build-fakeforge image image-server image-cli clean clean-data

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-z0-9-]+:.*## /{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# ── local development ────────────────────────────────────────────────────────────────────────────

dev-deps: ## Start dependency containers (caddy, fakeforge)
	$(COMPOSE_DEV) up -d --build --wait

dev-deps-forgejo: ## Start dependencies + local Forgejo, seed it and register its runner
	$(COMPOSE_DEV) --profile forgejo up -d --build --wait
	dev/forgejo/setup.sh

dev-down: ## Stop all dev containers
	$(COMPOSE_ALL) --profile forgejo --profile forgejo-runner --profile gitlab --profile cli down

run: web ## Run the server on the host (dev config, devseed; loads dev/forgejo.local.env if present)
	$(LOAD_FORGEJO_ENV) go run -tags $(DEV_TAGS) ./server/cmd/forge-pages-server --config $(DEV_CONFIG)

run-container: ## Run dependencies + containerised server
	$(COMPOSE_ALL) up --build

web-dev: web-deps ## Serve management with live reload against make run
	pnpm --filter web start

web-dev-viewer: web-deps ## Serve viewer login with live reload against make run
	pnpm --filter web start:viewer

e2e-web: web ## Playwright against the embedded apps (install Chromium first)
	pnpm --filter web e2e

fakeforge: ## Run the fake forge on the host (:9000)
	go run ./dev/fakeforge/cmd/fakeforge

deploy-example: ## Deploy examples/static-site to production (http://docs.pages.localhost:8080)
	dev/deploy.sh examples/static-site

deploy-preview: ## Deploy examples/spa as preview #1 (http://pr-1.docs.pages.localhost:8080)
	dev/deploy.sh examples/spa 1

# ── tests and checks ─────────────────────────────────────────────────────────────────────────────

test: web ## Unit + integration tests, with and without the devseed tag (embeds both web applications)
	VIEWERUI_REQUIRE=1 go test -race ./...
	go test -race -tags $(DEV_TAGS) ./...

test-acme: ## Certificate tests against a local ACME server and DNS (part of `make test`; ACME_REQUIRE=1 fails instead of skipping)
	go test -race -count=1 ./server/internal/tlsprovider/...

test-web: web-deps ## Angular unit tests (Vitest)
	pnpm --filter web test

e2e: web ## End-to-end tests (needs `make dev-deps-forgejo`; E2E_REQUIRE=1 fails instead of skipping)
	$(LOAD_FORGEJO_ENV) go test -tags e2e -count=1 -v ./server/e2e/...

fuzz: ## Run each fuzz target for FUZZTIME (default 30s)
	@for pkg in $$(go list ./...); do \
	  for f in $$(go test -list '^Fuzz' $$pkg 2>/dev/null | grep '^Fuzz'); do \
	    echo "== $$pkg $$f"; go test -run '^$$' -fuzz "^$$f$$" -fuzztime $(FUZZTIME) $$pkg || exit 1; \
	  done; \
	done

lint: lint-go format-check ## golangci-lint + prettier check

lint-go: ## golangci-lint
	$(TOOL) golangci-lint run

format-check: ## prettier check (md/yaml/json)
	pnpm -s format:check

fmt: ## Format Go (gofumpt via golangci-lint) and md/yaml/json (prettier)
	$(TOOL) golangci-lint fmt
	pnpm -s format

include dev/openapi.mk

generate: sqlc man generate-openapi-go web-deps ## Run all code generation
	pnpm --filter web generate:api

check-generated: check-openapi-go web-deps ## Verify generated Go, TypeScript, SQL and man pages
	pnpm --filter web check:api
	$(TOOL) sqlc diff -f server/sqlc.yaml
	$(TOOL) sqlc vet -f server/sqlc.yaml
	tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	go run ./cli/cmd/forge-pages __man "$$tmp"; \
	for page in forge-pages git-pages fp; do test -s "$$tmp/$$page.1"; done

sqlc: ## Generate type-safe queries
	$(TOOL) sqlc generate -f server/sqlc.yaml

man: ## Generate the forge-pages(1) man pages into ./man
	go run ./cli/cmd/forge-pages __man man/

# ── builds ───────────────────────────────────────────────────────────────────────────────────────

web-deps: ## Install the pnpm workspace (Angular apps and tooling) from the lockfile
	pnpm install --frozen-lockfile

web: web-deps ## Build and verify both Angular bundles for Go embedding
	pnpm --filter web build
	test -s server/internal/viewerui/dist/app/index.html
	test -s server/internal/managementui/dist/app/index.html

build: build-cli build-server ## Build release-mode binaries (no devseed) into ./dist

build-cli: ## Build the CLI (forge-pages, git-pages, fp) into ./dist
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/forge-pages ./cli/cmd/forge-pages
	ln -sf forge-pages dist/git-pages
	ln -sf forge-pages dist/fp

build-server: web ## Build the server (forge-pages-server) into ./dist
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/forge-pages-server ./server/cmd/forge-pages-server

build-fakeforge: ## Build the fake forge (dev only) into ./dist/dev
	CGO_ENABLED=0 go build -trimpath -o dist/dev/fakeforge ./dev/fakeforge/cmd/fakeforge

image: image-server image-cli ## Build the server and CLI images locally

image-server: ## Build the server image (SERVER_IMAGE, IMAGE_TAGS)
	docker build --build-arg LDFLAGS="$(LDFLAGS)" --build-arg TAGS="$(IMAGE_TAGS)" -f server/Dockerfile -t $(SERVER_IMAGE) .

image-cli: ## Build the CLI image (CLI_IMAGE)
	docker build --build-arg LDFLAGS="$(LDFLAGS)" -f cli/Dockerfile -t $(CLI_IMAGE) .

clean: ## Remove build output (keeps the dev data in ./.data)
	$(RM) -r dist man server/internal/viewerui/dist/app server/internal/managementui/dist/app web/projects/*/public/icons web/.angular web/test-results web/playwright-report

clean-data: ## Delete the dev data (./.data, shared by `make run` and `make run-container`)
	$(RM) -r .data
