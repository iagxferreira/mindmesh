.DEFAULT_GOAL := help
.PHONY: help install-app uninstall-app install browsers dev browser-dev build frontend-build bindings test test-ui test-visual check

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
	  '  check           typecheck, production build/exclusion, formatting, vet' \
	  '  install-app     build and add Mindmesh to the Linux app launcher (per user)' \
	  '  uninstall-app   remove the launcher entries, icons and desktop binary'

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

# main.go embeds the built frontend; bridge tests must not require it.
BRIDGE_SOURCES = $(filter-out main.go,$(wildcard *.go))

test:
	go test -race $(BRIDGE_SOURCES)
	go vet $(BRIDGE_SOURCES)

test-ui:
	cd frontend && npm run test:e2e

test-visual:
	cd frontend && npm run test:e2e -- --grep visual

check: frontend-build
	@test -z "$$(gofmt -l *.go)" || (echo 'Run gofmt on desktop Go sources'; exit 1)
	go vet -tags "$(WAILS_TAGS)" ./...

# Linux per-user install. GNOME takes launcher, dock and Alt-Tab icons from a
# .desktop entry matched by window class. The binary is named mindmesh-desktop
# because `mindmesh` is the CLI.
PREFIX ?= $(HOME)/.local
APPS := $(PREFIX)/share/applications
ICONS := $(PREFIX)/share/icons/hicolor
ENTRY = printf '%s\n' '[Desktop Entry]' 'Type=Application' 'Name=$(1)' \
	'Exec="$(PREFIX)/bin/mindmesh-desktop"' 'Icon=mindmesh' 'Terminal=false' \
	'Categories=Development;' 'StartupWMClass=$(2)'

install-app: build
	install -D -m 0755 build/bin/mindmesh '$(PREFIX)/bin/mindmesh-desktop'
	install -D -m 0644 build/appicon.svg '$(ICONS)/scalable/apps/mindmesh.svg'
	install -D -m 0644 build/windowicon.png '$(ICONS)/256x256/apps/mindmesh.png'
	install -d '$(APPS)'
	$(call ENTRY,Mindmesh,Mindmesh-desktop) > '$(APPS)/mindmesh.desktop'
	{ $(call ENTRY,Mindmesh (dev),Mindmesh-dev-linux-amd64); echo 'NoDisplay=true'; } > '$(APPS)/mindmesh-dev.desktop'
	-update-desktop-database '$(APPS)'

uninstall-app:
	rm -f '$(PREFIX)/bin/mindmesh-desktop' '$(APPS)/mindmesh.desktop' '$(APPS)/mindmesh-dev.desktop' \
	  '$(ICONS)/scalable/apps/mindmesh.svg' '$(ICONS)/256x256/apps/mindmesh.png'
