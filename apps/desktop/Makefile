.DEFAULT_GOAL := help
.PHONY: help install browsers dev browser-dev build frontend-build bindings test test-ui test-visual check

# Run with `mise exec -- make …` when the pinned Go/Node are not on PATH.
WAILS = go run github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
# Ubuntu 24.04 ships only WebKitGTK 4.1. For 4.0 hosts use `WAILS_TAGS=`.
WAILS_TAGS ?= webkit2_41

help:
	@printf '%s\n' 'Mindmesh desktop (host GUI, not a containerized native runtime)' \
	  '  install         npm ci (explicit dependency installation)' \
	  '  browsers        install pinned Playwright Chromium (no system packages)' \
	  '  dev             native Wails development; needs GTK/WebKit/display on Linux' \
	  '  browser-dev     browser preview without auth; native bridge required' \
	  '  build           production frontend + native application' \
	  '  frontend-build  production frontend + adapter-exclusion check' \
	  '  bindings        regenerate safe Wails TypeScript bindings' \
	  '  test            Go bridge/client HTTP tests, race detector, vet' \
	  '  test-ui         deterministic Playwright scenarios and visual checks' \
	  '  test-visual     compare reviewed visual baselines (never update)' \
	  '  check           typecheck, production build/exclusion, formatting, vet'

install:
	cd frontend && npm ci

browsers:
	cd frontend && npx --no-install playwright install chromium

dev:
	$(WAILS) dev -tags "$(WAILS_TAGS)"

browser-dev:
	cd frontend && npm run dev

build: frontend-build
	$(WAILS) build -s -tags "$(WAILS_TAGS)"

frontend-build:
	cd frontend && npm run build

bindings:
	$(WAILS) generate module -tags "$(WAILS_TAGS)"

test:
	go test -race app.go *_test.go
	go vet app.go *_test.go

test-ui:
	cd frontend && npm run test:e2e

test-visual:
	cd frontend && npm run test:e2e -- --grep visual

check: frontend-build
	@test -z "$$(gofmt -l *.go)" || (echo 'Run gofmt on desktop Go sources'; exit 1)
	go vet -tags "$(WAILS_TAGS)" ./...
