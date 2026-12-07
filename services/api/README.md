# Mindmesh API

Independent Go module: build and test from this directory with `GOWORK=off`.

## Database

`mindmesh-api migrate` applies `migrations/`, ensures the restricted
`mindmesh_api` login, and verifies role attributes, all in one transaction.

| Variable | Used by | Meaning |
| --- | --- | --- |
| `MIGRATION_DATABASE_URL` | migrate only | PostgreSQL superuser URL |
| `MINDMESH_RUNTIME_PASSWORD` | migrate only | Password to set on `mindmesh_api` (16+ characters) |

Never give the migration variables to the API server. The password is sent in an
`ALTER ROLE` statement, so do not enable PostgreSQL `log_statement` for it.

## Server

`mindmesh-api serve` (the default command).

| Variable | Default | Meaning |
| --- | --- | --- |
| `DATABASE_URL` | required | `mindmesh_api` URL; privileged roles are refused |
| `MINDMESH_LISTEN_ADDR` | `127.0.0.1:8080` | Listen address |
| `MINDMESH_REGISTRATION_ENABLED` | `false` | Open self-service registration (set `true` for local development) |
| `MINDMESH_REGISTER_RATE_PER_MINUTE` | `5` | Per client address, process-local |
| `MINDMESH_LOGIN_RATE_PER_MINUTE` | `10` | Per client address, process-local |

The server speaks plain HTTP. Any non-loopback deployment must terminate TLS in
front of it, and use `sslmode=verify-full` for a remote database. Rate limits key
on the direct peer address, so clients behind one proxy or NAT share a limit.

Code layout: `internal/usecase` (policy; no HTTP or pgx), `internal/httpapi`
(transport), `internal/postgres` (explicit pgx SQL and RLS transactions),
`internal/security` (Argon2id, tokens).

## Tests

Database tests need a real PostgreSQL superuser URL of a **disposable** cluster:
they create and drop `mm_test_*` databases and overwrite the cluster-wide
`mindmesh_api` password. Never point them at a development or production cluster.

```sh
MINDMESH_TEST_DATABASE_URL='postgres://postgres:...@127.0.0.1:5432/postgres?sslmode=disable' \
MINDMESH_REQUIRE_POSTGRES=1 GOWORK=off go test -race ./...
```

Without the URL they are skipped and prove nothing;
`MINDMESH_REQUIRE_POSTGRES=1` turns that into a failure.
