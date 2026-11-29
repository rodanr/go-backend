SHELL := /bin/bash
.DEFAULT_GOAL := help

GO      ?= go
BIN     := $(CURDIR)/bin
# Dev tools (sqlc, goose, oapi-codegen, ...) are pinned in tools.mod and run with `go tool`.
TOOL    := $(GO) tool -modfile=tools.mod
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Node tools (the OpenAPI bundler/linter Redocly, the migration linter squawk) are
# installed from tools/npm/package-lock.json with npm ci --ignore-scripts, so their
# versions and integrity hashes are pinned like the Go tools.
NPM_BIN := $(CURDIR)/tools/npm/node_modules/.bin
REDOCLY := $(NPM_BIN)/redocly
# sqlc reads this only for `sqlc vet`; `sqlc generate` is static.
export SQLC_DATABASE_URL ?= postgres://app_owner:app_owner@localhost:5432/app?sslmode=disable

# Binaries that are installed rather than run via `go tool`; versions pinned here.
GOLANGCI_LINT_VERSION := v2.15.0
LEFTHOOK_VERSION      := v2.2.2

.PHONY: help
help: ## List targets
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make \033[36m<target>\033[0m\n\n"} /^[a-zA-Z_-]+:.*##/ {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

##@ Setup
.PHONY: setup doctor
setup: $(BIN)/golangci-lint $(BIN)/lefthook ## Install pinned tools and git hooks
	$(BIN)/lefthook install
	@test -f .env || cp .env.example .env
	@echo "Setup complete. Next: make up && make migrate && make dev"

doctor: ## Check the local toolchain
	@scripts/doctor.sh

.PHONY: tools
tools: $(BIN)/golangci-lint ## Install the pinned golangci-lint (used by CI)

$(BIN)/golangci-lint:
	GOBIN=$(BIN) $(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

$(BIN)/lefthook:
	GOBIN=$(BIN) $(GO) install github.com/evilmartians/lefthook/v2@$(LEFTHOOK_VERSION)

##@ Run
.PHONY: up down reset-db dev run build migrate image
up: ## Start Postgres and Mailpit
	docker compose up -d --wait

down: ## Stop local services
	docker compose down

reset-db: ## Destroy and recreate the local database
	docker compose down -v
	docker compose up -d --wait
	$(MAKE) migrate

dev: up ## Run with hot reload (loads .env)
	@test -f .env || cp .env.example .env
	@set -a; . ./.env; set +a; $(TOOL) air

run: ## Run once without hot reload (loads .env)
	@test -f .env || cp .env.example .env
	@set -a; . ./.env; set +a; $(GO) run ./cmd/app serve

build: ## Build bin/app
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o $(BIN)/app ./cmd/app

migrate: ## Apply database migrations (as the schema owner)
	@test -f .env || cp .env.example .env
	@set -a; . ./.env; set +a; $(GO) run ./cmd/app migrate

image: ## Build the container image
	docker build --build-arg VERSION=$(VERSION) -t go-backend:$(VERSION) .

##@ Code generation
.PHONY: gen gen-check
$(REDOCLY): tools/npm/package.json tools/npm/package-lock.json
	npm ci --ignore-scripts --no-audit --no-fund --prefix tools/npm
	@touch $@

gen: $(REDOCLY) ## Regenerate code from api/*.yaml and feature SQL (never edit internal/gen by hand)
	$(REDOCLY) bundle api/openapi.yaml --config api/redocly.yaml -o api/bundled.yaml
	$(TOOL) oapi-codegen -config api/codegen/server.yaml api/bundled.yaml
	$(TOOL) oapi-codegen -config api/codegen/client.yaml api/bundled.yaml
	$(TOOL) sqlc generate

gen-check: $(REDOCLY) ## Fail if the OpenAPI spec is invalid or generated code is stale
	$(REDOCLY) lint api/openapi.yaml --config api/redocly.yaml
	$(MAKE) gen
	@git diff --exit-code --stat -- internal/gen || (echo "Generated code is stale: run 'make gen' and commit the result."; exit 1)
	@test -z "$$(git ls-files --others --exclude-standard internal/gen)" || (echo "Untracked generated files: run 'make gen' and commit."; exit 1)

##@ Database
.PHONY: db-check db-update migration
db-check: ## Prove migrations, sqlc vet, migration safety and the schema snapshot in a throwaway Postgres 18
	@scripts/db-check.sh

db-update: ## Rewrite db/schema.sql after a migration
	@UPDATE=1 scripts/db-check.sh

migration: ## Create a migration: make migration name=add_notes
	@test -n "$(name)" || (echo "usage: make migration name=<snake_case_name>"; exit 1)
	@scripts/new-migration.sh $(name)

##@ Quality
.PHONY: fmt fmt-check vet lint test-unit test fuzz vuln tidy-check docs-check check
fmt: $(BIN)/golangci-lint ## Format code
	$(BIN)/golangci-lint fmt ./...

fmt-check: $(BIN)/golangci-lint ## Fail if code is not formatted
	@diff="$$($(BIN)/golangci-lint fmt --diff ./... 2>&1)"; \
	if [ -n "$$diff" ]; then echo "$$diff"; echo "Run: make fmt"; exit 1; fi

vet: ## go vet
	$(GO) vet ./...

lint: $(BIN)/golangci-lint ## Lint (includes architecture rules via the arch test)
	$(BIN)/golangci-lint run ./...

test-unit: ## Fast loop, no Docker: architecture rules + all non-database tests
	$(GO) test -short -count=1 ./...

test: ## Full suite with real Postgres (needs Docker); skipped DB tests fail
	REQUIRE_DOCKER=1 $(GO) test -race -shuffle=on -count=1 ./...

fuzz: ## Fuzz the parsers of untrusted input, gently (FUZZTIME=10s per target, FUZZ_CPUS=2)
	@scripts/fuzz.sh

vuln: ## Scan dependencies for known vulnerabilities
	$(TOOL) govulncheck ./...

tidy-check: ## Fail if go.mod/go.sum or tools.mod/tools.sum are not tidy
	$(GO) mod tidy -diff
	@# tools.mod is checked in an empty directory: tidying it in place would scan this repo's packages.
	@tmp="$$(mktemp -d)" && cp tools.mod "$$tmp/go.mod" && cp tools.sum "$$tmp/go.sum" && \
	  (cd "$$tmp" && $(GO) mod tidy -diff); rc=$$?; rm -rf "$$tmp"; exit $$rc

docs-check: ## Check doc links, paths, make targets, rule globs and stale wording
	$(GO) run ./tools/docscheck

check: fmt-check vet gen-check lint test db-check vuln tidy-check docs-check ## Everything CI runs
	@echo "All checks passed."

##@ Template
.PHONY: feature newfeature-sync scaffold-smoke rename
feature: ## Scaffold a feature: make feature name=projects singular=project [apply=1]
	@test -n "$(name)" -a -n "$(singular)" || (echo "usage: make feature name=<plural> singular=<singular> [apply=1]"; exit 1)
	$(GO) run ./tools/newfeature --name $(name) --singular $(singular) $(if $(apply),--apply,)

newfeature-sync: ## Refresh the scaffold templates after changing internal/notes
	$(GO) run ./tools/newfeature sync

scaffold-smoke: ## Scaffold, wire, generate, build and test a new feature in a scratch copy (needs Docker)
	@scripts/scaffold-smoke.sh

rename: ## Rename the project: make rename name=acme-api module=github.com/me/acme-api [apply=1]
	@test -n "$(name)" -a -n "$(module)" || (echo "usage: make rename name=<project> module=<go module path> [apply=1]"; exit 1)
	$(GO) run ./tools/rename --name $(name) --module $(module) $(if $(apply),--apply,)
