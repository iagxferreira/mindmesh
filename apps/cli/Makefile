# Standalone CLI module targets. Nothing here signs in, creates agents, or
# touches the credentials folder.
GO ?= go
BINARY := bin/mindmesh
export GOWORK := off

.DEFAULT_GOAL := help
.PHONY: help build install test vet fmt fmt-check check

help: ## List targets
	@awk -F':.*## ' '/^[a-z-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(firstword $(MAKEFILE_LIST))

build: ## Build bin/mindmesh
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BINARY) ./cmd/mindmesh

install: ## Install mindmesh into GOBIN (or GOPATH/bin)
	CGO_ENABLED=0 $(GO) install -trimpath ./cmd/mindmesh

test: ## Unit and bridge tests with the race detector (no server needed)
	$(GO) test -race -count=1 ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go sources
	gofmt -w .

fmt-check: ## Fail on unformatted Go sources
	@files="$$(gofmt -l .)"; test -z "$$files" || { echo "$$files"; exit 1; }

check: fmt-check vet test ## Formatting, vet, and tests
