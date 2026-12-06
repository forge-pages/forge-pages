# Same tasks as the .run/ configurations, for terminal users. `make help` lists them.
SHELL := /bin/bash
.DEFAULT_GOAL := help

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG     := github.com/forge-pages/forge-pages
LDFLAGS := -s -w -X $(PKG)/internal/version.Version=$(VERSION) \
           -X $(PKG)/internal/version.Commit=$(COMMIT) -X $(PKG)/internal/version.Date=$(DATE)
DEV_TAGS := devseed
COMPOSE_DEV := docker compose -f compose-dev.yml
COMPOSE_ALL := docker compose -f compose-dev.yml -f compose-server.yml
FUZZTIME ?= 30s

.PHONY: help dev-deps dev-deps-forgejo dev-down run run-container fakeforge deploy-example deploy-preview \
        test e2e fuzz lint fmt generate sqlc build image man clean

help: ## Show this help
	@awk 'BEGIN{FS=":.*## "} /^[a-z-]+:.*## /{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

dev-deps: ## Start dependency containers (caddy, fakeforge)
	$(COMPOSE_DEV) up -d --build

dev-deps-forgejo: ## Start dependencies + local Forgejo and seed it
	$(COMPOSE_DEV) --profile forgejo up -d --build
	dev/forgejo/setup.sh

dev-down: ## Stop all dev containers
	$(COMPOSE_ALL) --profile forgejo --profile gitlab --profile cli down

run: ## Run the server on the host (dev config, devseed)
	go run -tags $(DEV_TAGS) ./cmd/forge-pages server --config dev/server.dev.yml

run-container: ## Run dependencies + containerised server
	$(COMPOSE_ALL) up --build

fakeforge: ## Run the fake forge on the host
	go run ./cmd/fakeforge --addr :9000 --issuer http://localhost:9000 --config dev/fakeforge.yml

deploy-example: ## Deploy examples/static-site to production (http://docs-acme.pages.localhost:8080)
	dev/deploy.sh examples/static-site

deploy-preview: ## Deploy examples/spa as preview #1 (http://pr-1.docs-acme.pages.localhost:8080)
	dev/deploy.sh examples/spa 1

test: ## Unit + integration tests
	go test -race ./...

e2e: ## End-to-end tests (needs `make dev-deps-forgejo`)
	go test -tags e2e -count=1 ./e2e/...

fuzz: ## Run each fuzz target for FUZZTIME (default 30s)
	@for pkg in $$(go list ./...); do \
	  for f in $$(go test -list '^Fuzz' $$pkg 2>/dev/null | grep '^Fuzz'); do \
	    echo "== $$pkg $$f"; go test -run '^$$' -fuzz "^$$f$$" -fuzztime $(FUZZTIME) $$pkg || exit 1; \
	  done; \
	done

lint: ## golangci-lint + prettier check
	golangci-lint run
	pnpm -s format:check

fmt: ## Format Go (gofumpt via golangci-lint) and md/yaml/json (prettier)
	golangci-lint fmt
	pnpm -s format

generate: sqlc man ## Run all code generation

sqlc: ## Generate type-safe queries
	sqlc generate

build: ## Build release-mode binaries into ./dist
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/forge-pages ./cmd/forge-pages
	ln -sf forge-pages dist/git-pages
	ln -sf forge-pages dist/fp
	CGO_ENABLED=0 go build -trimpath -o dist/fakeforge ./cmd/fakeforge

image: ## Build the server and CLI images locally
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t forge-pages:dev .
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -f Dockerfile.cli -t forge-pages-cli:dev .

man: ## Generate the forge-pages(1) man pages into ./man
	go run ./cmd/forge-pages __man man/

clean: ## Remove build output and local data
	$(RM) -r dist man .data
