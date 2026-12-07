# Standalone CLI module targets. Nothing here signs in, creates agents, or
# touches the credentials folder.
GO ?= go
BINARY := bin/mindmesh
export GOWORK := off

# Install location. The default needs no sudo; override with e.g.
# `make install PREFIX=/opt/mindmesh` for another user-writable location.
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X mindmesh.local/cli/internal/cli.Version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build install uninstall test vet fmt fmt-check check

help: ## List targets
	@awk -F':.*## ' '/^[a-z-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(firstword $(MAKEFILE_LIST))

build: ## Build bin/mindmesh with the version stamped in
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) ./cmd/mindmesh

install: build ## Install mindmesh into $(BINDIR) (default ~/.local/bin)
	install -d -m 0755 '$(BINDIR)'
	install -m 0755 $(BINARY) '$(BINDIR)/mindmesh'
	@'$(BINDIR)/mindmesh' version
	@case ":$$PATH:" in *':$(BINDIR):'*) ;; *) \
	  echo "Note: $(BINDIR) is not on your PATH; add it to use 'mindmesh' directly.";; esac

uninstall: ## Remove mindmesh from $(BINDIR); stored agent tokens are kept
	rm -f '$(BINDIR)/mindmesh'
	@echo "Removed $(BINDIR)/mindmesh. Agent tokens stay in ~/.config/mindmesh/credentials; revoke agents with 'mindmesh agent revoke' first if you no longer need them."

test: ## Unit and bridge tests with the race detector (no server needed)
	$(GO) test -race -count=1 ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go sources
	gofmt -w .

fmt-check: ## Fail on unformatted Go sources
	@files="$$(gofmt -l .)"; test -z "$$files" || { echo "$$files"; exit 1; }

check: fmt-check vet test ## Formatting, vet, and tests
