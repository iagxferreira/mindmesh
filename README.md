# Mindmesh

Keep your team connected without breaking your flow.

**To install and use it, see [the installation guide](docs/install.md).**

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
| `make setup` | Install locked frontend dependencies |
| `make install` / `make update` / `make uninstall` | Install, update (fast-forward pull + reinstall) or remove the `mindmesh` CLI in `~/.local/bin` |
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
| `make env` | Create `.env` with random local secrets (never overwrites) |
| `make test-api-docker` | Run backend tests in Docker against a disposable PostgreSQL |

Module Makefiles also work independently, for example
`make -C services/api test` and `make -C apps/desktop test-ui`.
Commands requiring feature code become executable once their dependent feature
branches are integrated; they are not evidence those checks have passed.

## Running the stack with Docker

```sh
make env    # once: writes .env from .env.example's variables with random values
make up     # builds the API image, starts PostgreSQL, migrates, waits for /readyz
curl -fsS http://127.0.0.1:8080/readyz
make down   # stops containers; the db-data volume is kept
```

`compose.yaml` runs three services. `db` is PostgreSQL 18.7; it is not published
to the host. `migrate` is a one-shot job; it is the only service with the
superuser credential, and it creates the restricted `mindmesh_api` role. `api`
runs as non-root with a read-only filesystem and dropped capabilities, and is
published on loopback only. The `test` profile adds a separate tmpfs-backed
`db-test` and the `api-test` image. Never run `docker compose down -v`: it deletes
the database. API variables are documented in
[`services/api/README.md`](services/api/README.md).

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
