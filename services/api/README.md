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
