# Mindmesh API

Independent Go module (the Makefile sets `GOWORK=off`). `make` lists targets.

```sh
make check              # gofmt check, vet, tests that need no database
make build              # bin/mindmesh-api
make migrate            # needs the migration variables below
make run                # needs DATABASE_URL
make test-integration   # needs MINDMESH_TEST_DATABASE_URL (disposable cluster)
make docker-build       # runtime image; docker-build-test for the test image
```

There are no database init scripts: `migrate` creates every role.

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
| `MINDMESH_TRUSTED_PROXIES` | empty | Comma-separated IPs or CIDRs of reverse proxies whose `X-Forwarded-For` names the client |

The server speaks plain HTTP. Any non-loopback deployment must terminate TLS in
front of it, and use `sslmode=verify-full` for a remote database.

Rate limits (register, join, login, password, failed `/mcp` authentication) key
on the direct peer address, so clients behind one proxy or NAT share a limit. To
limit each client behind a reverse proxy, list the proxy in
`MINDMESH_TRUSTED_PROXIES`. For those peers only, the client is the rightmost
`X-Forwarded-For` address that is not itself listed. A missing header, a
malformed entry reached before that address (including `ip:port`), or only
listed addresses fall back to the peer. Invalid entries and `/0` prefixes stop
startup. List only proxies that append to or overwrite the header, as narrowly
as possible: any host in a listed range can choose its own rate limit key.
`Forwarded` and `X-Real-IP` are ignored.

Code layout: `internal/usecase` (policy; no HTTP or pgx), `internal/httpapi`
(HTTP transport and `/mcp` authentication), `internal/mcpapi` (MCP tools), `internal/postgres` (explicit pgx SQL and RLS transactions),
`internal/security` (Argon2id, tokens).

## Agents and MCP

Contract: `docs/contracts/agents-mcp-v1.md`. No new environment variables; run
`migrate` to apply `0002_agents.sql` (readiness fails until then).

- `/v1/agents` (session token): create, list, rotate, revoke your own agents.
  At most 20 unrevoked agents per user, expired ones included; revoke to free a
  slot. Tokens last 90 days and are returned only by create and rotate.
- `POST /mcp` (agent token): stateless Streamable HTTP, protocol 2026-07-28 or
  2025-11-25, tools `whoami`, `list_teammates`, `ask_teammate`,
  `get_request`, `check_inbox`, `reply_request`. 1 MiB bodies; 120 requests per minute per
  agent, process-local. A client address (see `MINDMESH_TRUSTED_PROXIES`) with 300 failed authentications in a
  minute gets 429 before any lookup; agents behind one NAT or untrusted proxy
  share that budget. Logging out does not disconnect agents; revoke them.
- 2026-07-28 requests need the `MCP-Protocol-Version`, `Mcp-Method`, and (for
  tool calls) `Mcp-Name` headers, as the protocol specifies.
- Cross-origin browser requests get 403. A request arriving on a loopback
  address with a non-loopback `Host` also gets 403 (DNS rebinding protection), so
  a TLS proxy on the same machine must send a loopback `Host` to `/mcp` or reach
  the API over a non-loopback address.

## Members

Contract: `docs/contracts/fast-track-v1.md`; run `migrate` for
`0003_members.sql`. The registrant is the admin; admins create members with a
temporary password or issue single-use invite codes (7 days). Invitations work
even when self-service registration is disabled. Join shares the registration
rate setting and password changes the login rate setting, each with its own
per-address window.

Run `migrate` for `0005_verified_session.sql` and `0006_invitation_lock.sql`
before starting this version: login depends on the former, and readiness fails
until both are applied.

## Fast Track

Run `migrate` for `0004_requests.sql`. People list, answer, decline, and defer
requests under `/v1/fast-track/requests`; agents ask through MCP, at most 20
unfinished requests each. Request and answer text is never logged. Revoking an
agent keeps its requests.

### Agent requests

Contract: `docs/contracts/fast-track-v2.md`; run `migrate` for
`0007_agent_requests.sql` (readiness fails until then). Existing requests become
`kind: person`; existing agents keep their scopes.

An agent request moves through four human approvals
(`POST …/{id}/approve`, or `…/decline`). Visibility is applied in the queries,
under tenant RLS, and a reply the viewer may not read is never selected.
`app.request_approvals` is append-only, and an agent request can only be inserted
in `awaiting_send`.

The addressee's agents find approved requests with `check_inbox` and draft a
reply with `reply_request`, which needs the new `requests:respond` scope and `requests:read`.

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

## Containers

Build from the repository root:

```sh
docker build -f services/api/Dockerfile -t mindmesh-api .
docker build -f services/api/Dockerfile --target test -t mindmesh-api-test .
```

The image runs as UID 65532, works with a read-only root filesystem, and takes
`serve` (default), `migrate`, or `healthcheck` (readiness) as its command.

### Compose wiring

The root `compose.yaml` should provide the following. Passwords come from an
uncommitted `.env` and must be URL-safe (for example hex).

| Service | Image / target | Command | Environment |
| --- | --- | --- | --- |
| `db` | `postgres:18.7-trixie`, volume on `/var/lib/postgresql` | default | `POSTGRES_PASSWORD`, `POSTGRES_DB=mindmesh` |
| `migrate` | runtime | `migrate` | `MIGRATION_DATABASE_URL=postgres://postgres:${POSTGRES_PASSWORD}@db:5432/mindmesh?sslmode=disable`, `MINDMESH_RUNTIME_PASSWORD` |
| `api` | runtime | `serve` | `DATABASE_URL=postgres://mindmesh_api:${MINDMESH_RUNTIME_PASSWORD}@db:5432/mindmesh?sslmode=disable`, `MINDMESH_REGISTRATION_ENABLED=true` (development only) |
| `db-test` | `postgres:18.7-trixie`, no persistent volume | default | `POSTGRES_PASSWORD` (test-only) |
| `api-test` | `test` | default | `MINDMESH_TEST_DATABASE_URL=postgres://postgres:...@db-test:5432/postgres?sslmode=disable` |

- `db` and `db-test` need a TCP healthcheck: `pg_isready -h 127.0.0.1 -U postgres`.
- `migrate` waits for `db` healthy; `api` waits for `migrate`
  `service_completed_successfully`.
- Publish `127.0.0.1:8080:8080` only; do not publish the database.
- `api`: `read_only: true`, `cap_drop: [ALL]`,
  `security_opt: [no-new-privileges:true]`, `stop_grace_period: 20s`.
- `db-test` must be separate from `db`; put the test services in a `test` profile.

```sh
docker compose build
docker compose up -d --wait api          # runs migrate first
curl -fsS http://127.0.0.1:8080/readyz
docker compose run --rm migrate          # explicit re-run; idempotent
docker compose --profile test run --rm --build api-test
docker compose stop                      # never `down -v`: it deletes data
```
