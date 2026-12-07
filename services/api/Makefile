# Standalone API module targets. Nothing here creates, resets, or deletes databases
# other than the isolated mm_test_* ones made by test-integration.
GO ?= go
DOCKER ?= docker
IMAGE ?= mindmesh-api
BINARY := bin/mindmesh-api
export GOWORK := off

.DEFAULT_GOAL := help
.PHONY: help run migrate build test test-integration vet fmt fmt-check check docker-build docker-build-test

help: ## List targets
	@awk -F':.*## ' '/^[a-z-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(firstword $(MAKEFILE_LIST))

run: ## Serve the API (needs DATABASE_URL)
	$(GO) run ./cmd/mindmesh-api serve

migrate: ## Migrate (needs MIGRATION_DATABASE_URL, MINDMESH_RUNTIME_PASSWORD)
	$(GO) run ./cmd/mindmesh-api migrate

build: ## Build the static binary into bin/
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BINARY) ./cmd/mindmesh-api

test: ## Tests without a database; PostgreSQL tests are skipped
	env -u MINDMESH_TEST_DATABASE_URL -u MINDMESH_REQUIRE_POSTGRES $(GO) test ./...

test-integration: ## All tests, race detector, real disposable PostgreSQL
	@test -n "$$MINDMESH_TEST_DATABASE_URL" || { echo "Set MINDMESH_TEST_DATABASE_URL to a superuser URL of a DISPOSABLE PostgreSQL cluster." >&2; exit 1; }
	MINDMESH_REQUIRE_POSTGRES=1 $(GO) test -race -count=1 ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go sources
	gofmt -w .

fmt-check: ## Fail on unformatted Go sources
	@files="$$(gofmt -l .)"; test -z "$$files" || { echo "$$files"; exit 1; }

check: fmt-check vet test ## Non-mutating checks without a database

docker-build: ## Build the runtime image (also used to migrate)
	$(DOCKER) build -f Dockerfile --target runtime -t $(IMAGE) ../..

docker-build-test: ## Build the test image
	$(DOCKER) build -f Dockerfile --target test -t $(IMAGE)-test ../..
