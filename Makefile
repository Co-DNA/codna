# CoDNA development tasks.
#
# CONTAINER selects the runtime. Podman is the default: daemonless, rootless,
# Apache-2.0, and no Docker Desktop licensing question. Override for docker:
#   make up CONTAINER=docker

CONTAINER ?= podman
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT    ?= $(shell git rev-parse --short HEAD 2>/dev/null)
DATE      ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
IMAGE     ?= codna:$(VERSION)

LDFLAGS := -s -w \
  -X github.com/Co-DNA/codna/internal/version.Version=$(VERSION) \
  -X github.com/Co-DNA/codna/internal/version.Commit=$(COMMIT) \
  -X github.com/Co-DNA/codna/internal/version.BuildDate=$(DATE)

# Load .env so migrate/run work without the caller exporting anything.
ifneq (,$(wildcard .env))
include .env
export
endif

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
	  awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

## --- development ----------------------------------------------------------

.PHONY: web
web: ## Build the web UI into web/build (embedded by the next go build)
	cd web && npm install --no-audit --no-fund && npm run build

.PHONY: dev-web
dev-web: ## Run the UI on Vite with hot reload, proxying /api to :8080
	cd web && npm run dev

.PHONY: release
release: web build ## Build the UI and a binary containing it

.PHONY: seed
seed: build ## Import CoDNA's own docs as a working corpus (needs migrate + bootstrap)
	deploy/dev/seed.sh

.PHONY: build
build: ## Build the codna binary into bin/
	@mkdir -p bin
	go build -trimpath -ldflags="$(LDFLAGS)" -o bin/codna ./cmd/codna

.PHONY: run
run: ## Run the server against local dependencies
	go run ./cmd/codna serve

.PHONY: test
test: ## Run tests (needs `make up`; integration tests skip without it)
	go test ./... -race -count=1 -timeout 5m

.PHONY: vulns
vulns: ## Known vulnerabilities in the Go modules the code calls and the packages the web UI ships
	go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
	cd web && npm audit --omit=dev

.PHONY: test-clean
test-clean: ## Drop the per-package test databases
	@$(CONTAINER) compose exec -T postgres psql -U codna -d postgres -tAc \
	  "SELECT datname FROM pg_database WHERE datname LIKE 'codna_test%'" | \
	  while read -r db; do [ -n "$$db" ] && $(CONTAINER) compose exec -T postgres dropdb -U codna "$$db"; done
	@echo "test databases dropped"

.PHONY: fmt
fmt: ## Format and tidy
	gofmt -w .
	go mod tidy

.PHONY: web-check
web-check: ## Type-check the web UI
	cd web && npx svelte-kit sync && npx svelte-check --tsconfig ./tsconfig.json

.PHONY: web-test
web-test: ## Unit tests for the web UI's pure logic (vitest)
	cd web && npm run test:unit

.PHONY: e2e
e2e: ## Browser tests against a running CoDNA (needs `make release && ./bin/codna serve`)
	@# A second person for the specs that need one, and a management token for
	@# the ones that add people: no person can, not even the first.
	@./bin/codna people list --all | grep -q '^dana@codna.local ' || \
		CODNA_PERSON_PASSWORD=a-long-enough-password ./bin/codna people create dana@codna.local --name Dana
	cd web && CODNA_E2E_TOKEN=$$(../bin/codna tokens create "e2e $$(date +%s)" --expires-in-days 1) npx playwright test

.PHONY: docs
docs: ## Rewrite docs/reference from the code it describes
	go test ./internal/refdoc ./cmd/codna -run Reference -count=1 -update-docs

.PHONY: notices
notices: ## Rewrite the third-party licence files served at /licenses/ (after changing a dependency)
	go run ./internal/tools/notices
	cd web && npm run build

.PHONY: shots
shots: ## Capture screenshots of every screen into web/shots
	cd web && npx playwright test screenshots

.PHONY: lint
lint: ## Vet and check formatting
	go vet ./...
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "unformatted:"; echo "$$out"; exit 1; fi
	@echo "lint ok"

## --- local dependencies ---------------------------------------------------

.PHONY: up
up: ## Start Postgres and Typesense
	$(CONTAINER) compose up -d

.PHONY: down
down: ## Stop dependencies (keeps volumes)
	$(CONTAINER) compose down

.PHONY: reset
reset: ## Stop dependencies and DELETE all local data
	$(CONTAINER) compose down -v

.PHONY: logs
logs: ## Tail dependency logs
	$(CONTAINER) compose logs -f

## --- database -------------------------------------------------------------

.PHONY: migrate
migrate: ## Apply pending migrations
	go run ./cmd/codna migrate up

.PHONY: migrate-down
migrate-down: ## Roll back the most recent migration
	go run ./cmd/codna migrate down

.PHONY: migrate-status
migrate-status: ## Show migration status
	go run ./cmd/codna migrate status

.PHONY: psql
psql: ## Open a psql shell
	$(CONTAINER) compose exec postgres psql -U codna -d codna

## --- container and deployment ---------------------------------------------

.PHONY: image
image: ## Build the OCI image
	$(CONTAINER) build -f Containerfile -t $(IMAGE) \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg BUILD_DATE=$(DATE) .

.PHONY: deploy-check
deploy-check: ## Validate the Kubernetes manifests and Helm chart
	@command -v kubectl >/dev/null && kubectl kustomize deploy/kubernetes/ >/dev/null && echo "kustomize ok" || echo "kubectl not installed, skipped"
	@command -v helm >/dev/null && helm lint deploy/helm/codna \
	  --set secrets.databaseURL=x --set secrets.typesenseAPIKey=x --set secrets.sessionSecret=0000000000000000000000000000000000000000000000000000000000000000 \
	  >/dev/null && echo "helm ok" || echo "helm not installed, skipped"

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf bin/
