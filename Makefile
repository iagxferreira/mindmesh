.DEFAULT_GOAL := help

DOCKER ?= docker
COMPOSE ?= $(DOCKER) compose

.PHONY: help doctor setup install update uninstall check check-api check-desktop test test-shared test-api \
	test-desktop test-ui test-visual test-integration build api-run api-build \
	desktop-dev desktop-build browser-dev up down logs ps db-up migrate docker-build \
	env prod-env prod-up prod-down prod-logs prod-backup test-api-docker check-cli test-cli verify

help: ## Show development commands
	@awk 'BEGIN { FS = ":.*## "; printf "\nMindmesh development\n\n" } /^[a-zA-Z0-9_-]+:.*## / { printf "  %-22s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

doctor: ## Report available tools and native/container prerequisites
	@sh scripts/doctor.sh

setup: ## Install locked desktop dependencies; does not install system packages
	$(MAKE) -C apps/desktop install

install: ## Build and install the mindmesh CLI into ~/.local/bin (override with PREFIX=)
	$(MAKE) -C apps/cli install

update: ## Pull the latest changes (fast-forward only), then reinstall the CLI
	@if git rev-parse --abbrev-ref --symbolic-full-name '@{u}' >/dev/null 2>&1; then \
	  git pull --ff-only; \
	else \
	  echo "No upstream branch is configured; reinstalling from the current checkout."; \
	fi
	$(MAKE) install

uninstall: ## Remove the installed mindmesh CLI; agent tokens are kept
	$(MAKE) -C apps/cli uninstall

test-shared: ## Check shared Go formatting, vet, and race tests
	@sh scripts/check-shared.sh

check-api: ## Run the API module's static checks
	$(MAKE) -C services/api check

check-desktop: ## Typecheck and verify the desktop production build boundary
	$(MAKE) -C apps/desktop check

check-cli: ## Run the CLI's formatting, vet, and tests
	$(MAKE) -C apps/cli check

check: test-shared check-api check-cli check-desktop ## Run all module static checks

test-api: ## Run backend unit and handler tests
	$(MAKE) -C services/api test

test-desktop: ## Run desktop Go bridge tests
	$(MAKE) -C apps/desktop test

test-cli: ## Run CLI unit and MCP bridge tests
	$(MAKE) -C apps/cli test

test: test-shared test-api test-cli test-desktop ## Run local unit/handler/bridge tests

test-ui: ## Run desktop Playwright behavior checks
	$(MAKE) -C apps/desktop test-ui

test-visual: ## Check visual baselines without approving or updating them
	$(MAKE) -C apps/desktop test-visual

verify: ## Run check, test, Docker API tests, UI, and visual checks in order; needs Docker, make setup, and a .env from make env
	$(MAKE) check
	$(MAKE) test
	$(MAKE) test-api-docker
	$(MAKE) test-ui
	$(MAKE) test-visual

test-integration: ## Real-PostgreSQL backend tests, then live acceptance (fails if env is missing)
	$(MAKE) -C services/api test-integration
	$(MAKE) -C tests/integration acceptance

api-run: ## Run API on the host with explicit database configuration
	$(MAKE) -C services/api run

api-build: ## Build the API independently
	$(MAKE) -C services/api build

desktop-dev: ## Run native Wails development mode on a supported host
	$(MAKE) -C apps/desktop dev

desktop-build: ## Build the native desktop app on a supported host
	$(MAKE) -C apps/desktop build

browser-dev: ## Preview desktop React UI; not a native Wails substitute
	$(MAKE) -C apps/desktop browser-dev

build: api-build desktop-build ## Build API and native desktop modules

env: ## Create .env with random local secrets; never overwrites an existing file
	@if [ -e .env ]; then echo ".env already exists; leaving it unchanged."; exit 0; fi; \
	umask 077; { \
	  echo "POSTGRES_PASSWORD=$$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; \
	  echo "MINDMESH_RUNTIME_PASSWORD=$$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; \
	  echo "TEST_POSTGRES_PASSWORD=$$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; \
	} > .env; echo "Created .env (mode 600). Keep it out of version control."

PROD = $(COMPOSE) -f compose.prod.yaml --env-file .env.production

prod-env: ## Create .env.production (needs DOMAIN=); never overwrites
	@test -n "$(DOMAIN)" || { echo "Set DOMAIN=your.domain"; exit 1; }
	@if [ -e .env.production ]; then echo ".env.production already exists; leaving it unchanged."; exit 0; fi; \
	umask 077; { \
	  echo "MINDMESH_DOMAIN=$(DOMAIN)"; \
	  echo "POSTGRES_PASSWORD=$$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; \
	  echo "MINDMESH_RUNTIME_PASSWORD=$$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; \
	} > .env.production; echo "Created .env.production (mode 600). Back it up privately."

prod-up: ## Build and start the production stack
	$(PROD) up -d --build --wait

prod-down: ## Stop production services; keeps data
	$(PROD) down

prod-logs: ## Follow production logs
	$(PROD) logs -f

prod-backup: ## Dump roles and database into backups/
	sh deploy/backup.sh

docker-build: ## Build the API runtime image through Compose
	$(COMPOSE) build api

test-api-docker: ## Run backend tests in Docker against a disposable PostgreSQL
	$(COMPOSE) --profile test run --rm --build api-test

db-up: ## Start PostgreSQL and wait for its health check
	$(COMPOSE) up -d --wait db

migrate: db-up ## Run the one-shot migration service; never reset data
	$(COMPOSE) run --rm migrate

up: ## Build/start API and dependencies, waiting for readiness
	$(COMPOSE) up -d --build --wait api

down: ## Stop Compose services without deleting database volumes
	$(COMPOSE) down

logs: ## Follow API and PostgreSQL logs
	$(COMPOSE) logs -f api db

ps: ## Show Compose service status
	$(COMPOSE) ps
