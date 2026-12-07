# Mindmesh

Keep your team connected without breaking your flow.

Read [the vision](VISION.md), [project instructions](AGENTS.md), and
[the first-slice plan](docs/plans/001-tenants-auth.md).

## Development

This monorepo uses Go 1.27.2, Node 26.12.0, Wails v2.17.1, and PostgreSQL.
`mise install` installs the pinned Go/Node toolchains.

- `packages/go/`: shared transport DTOs and Go HTTP client.
- `services/api/`: independent Go API, migrations, tests, and Docker image.
- `apps/desktop/`: Wails Go bridge and React/TypeScript frontend.
- `tests/integration/`: independent acceptance checks.

Each Go module supports `GOWORK=off go test ./...` from its directory.
The root `go.work` links the local modules; it is not a root Go module.

Docker/Compose run instructions will land with the container-execution feature.
Native Linux Wails builds additionally require GTK3 and the supported WebKitGTK
development packages. Browser-based Playwright checks do not replace native
desktop checks.

## Current environment limitations

At initial setup, Go and the pinned Node installation are available. Docker,
PostgreSQL binaries, GTK/WebKit development packages, and Xvfb are not installed.
Container/PostgreSQL and native GUI checks must be reported as blocked until
those dependencies are supplied. No hosted repository remote is configured.

## Review

Use atomic Conventional Commits and feature-scoped PRs as described in
[the review policy](docs/engineering/change-review.md). No automatic PR merging.
