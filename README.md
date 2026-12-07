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

## Command entrypoints

Run `make help` for the common entrypoints. Use `mise exec -- make <target>` if
your shell has not activated the pinned tools.

| Command | Purpose |
| --- | --- |
| `make doctor` | Check tools, Docker daemon, and native prerequisites without installing anything |
| `make install` | Install locked frontend dependencies |
| `make up` | Build/start the containerized API and PostgreSQL with migrations/readiness |
| `make down` | Stop containers without deleting database data |
| `make logs` / `make ps` | Inspect running services |
| `make migrate` | Explicitly run the migration service |
| `make desktop-dev` | Run the native desktop app against the selected server |
| `make api-run` | Run only the Go API on the host |
| `make test` / `make check` | Run local tests and static/build checks |
| `make test-ui` / `make test-visual` | Run behavior checks or compare reviewed visual baselines |
| `make test-integration` | Run explicitly opted-in real-database acceptance tests |
| `make docker-build` | Build the API runtime image |

Module Makefiles also work independently, for example
`make -C services/api test` and `make -C apps/desktop test-ui`.
Commands requiring feature code/Compose become executable once their dependent
feature branches are integrated; they are not evidence those checks have passed.
The Compose file, service env configuration, and module-specific details land
with the corresponding execution features.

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
