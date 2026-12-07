# Stacked draft PR descriptions

Not published: no Git remote is configured. Merge in order, after review.
Verification ran on linux/amd64, Go 1.27.2, with a real PostgreSQL 18.7 from
user-space binaries. **No Docker is available: no image was built or run.**
Each commit passed gofmt, build, vet, `go mod tidy -diff`, and
`go test -race ./...` from an isolated export with `GOWORK=off`.

## 1. feat/api-tenant-storage (base: 37b9a2e) — 8c25d83

- Outcome: tenant schema, forced RLS, restricted runtime role, five narrow auth
  functions, `migrate` command.
- Excluded: HTTP server and use cases.
- Verification: restricted-role privileges; absent, empty and invalid context;
  foreign reads and writes (write grants exist only in a rolled-back test
  transaction, to exercise policies); composite references; pooled reuse after
  commit, rollback and error; atomicity; slug race; function grants and owner
  confinement. Deliberately weakening a policy and the PUBLIC revoke made four
  tests fail.
- Risks: migration needs a superuser; the runtime password appears in an
  `ALTER ROLE` statement; tenant context is trusted application state.

## 2. feat/api-registration (base: 1) — 4c93792

- Outcome: `/healthz`, `/readyz`, atomic `/v1/auth/register`, `serve`.
- Verification: validation boundaries, strict JSON, body and media limits, safe
  errors, rate limit, rollback after inserts, graceful drain, Argon2id (about
  56 ms per hash on the development machine; 19 MiB, t=2, p=1, 4 concurrent).
- Risks: process-local per-address rate limit; no TLS in the process.

## 3. feat/api-sessions (base: 2) — fd4492e

- Outcome: login, session, logout, authenticated empty inbox.
- Verification: expiry and revocation, dummy verification for unknown accounts,
  header handling, outage is 500 and not 401, real HTTP + PostgreSQL flow with
  the shared client including identical emails and a server restart.
- Risks: expired session rows are not purged; no per-account login throttle;
  the empty inbox proves nothing about future record isolation.

## 4. feat/api-container (base: 3) — 488e280, 7ed2952, and this note

- Outcome: multi-stage Dockerfile (test and non-root runtime), module Makefile,
  Compose interface in `../README.md`.
- Verification: Makefile targets except image builds; the Dockerfile's Go build
  steps reproduced on the host from the copied paths only; host smoke of the
  static binary (readiness before/after migration and during a database outage,
  SIGTERM, restart persistence, no secrets in API or PostgreSQL logs).
- Blocked: `docker build`, test image run, Compose startup, container user,
  read-only filesystem, HEALTHCHECK, volume persistence.
