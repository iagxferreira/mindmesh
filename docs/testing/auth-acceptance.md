# Independent first-slice acceptance

Scope: frozen `docs/contracts/auth-v1.md`, foundation `37b9a2e`. QA owns this
harness, not feature tests. No schema reset, `DROP`, `TRUNCATE`, volume deletion,
automatic server startup, or fixture cleanup is performed. Run only against a
disposable isolated deployment; uniquely named QA tenants remain for inspection.
Never point these commands at a shared pilot/production server.

For the integrated members and Fast Track slice, see
[the Fast Track security review](review-fast-track-security.md) for newer live evidence.

## Evidence boundaries

| Layer | What it proves | Current evidence |
| --- | --- | --- |
| Local Go diagnostics | Shared client behavior against controlled HTTP responses; harness compiles | Executed; findings below |
| Real HTTP API + PostgreSQL | Actual auth contract, races, tenant identity and revocation | Coordinator reports 4/4 normal HTTP tests passed against host-run API `1da6eff` |
| Direct PostgreSQL | Runtime-role RLS, pooled reuse, privileged functions, fixture expiry | Coordinator reports 3/3 passed on corrected scratch harness with user-space PostgreSQL 18.7 |
| Real Go desktop bridge + API | Private token ownership, state clearing, guarded navigation seam | Not implemented/executed here; awaiting integrated desktop |
| Playwright browser adapter | React behavior and reviewed visuals with deterministic fixtures | Frontend owner; no results reviewed yet |
| Native Wails smoke | Real IPC/window/runtime behavior | Blocked: GTK/WebKit/native dependencies unavailable |
| Docker/Compose | Reproducible migration/readiness/runtime credential isolation | Blocked: Docker unavailable |

Passing compilation or a diagnostic characterization test does **not** mean
authentication or security acceptance passed. Live tests skip by default, and
the diagnostic probe intentionally reports findings without asserting hardening.
Always retain verbose test output and list skips in acceptance reports.

## Module and safe local checks

Run from `tests/integration`:

```sh
make help
make test
make vet
make race
```

`make` defaults to help. `make test` compiles the entire harness but runs **only**
the local client diagnostic probe, even if live environment variables are set.
Its success is not live acceptance. Direct `go test ./...` retains the original
opt-in/skip behavior; report those skips, never present them as passed checks.
Make targets use `GOWORK=off`, `GOTOOLCHAIN=local`, and `-mod=readonly`, consume pinned dependencies
(Go may populate its module cache), and never run installs, migrations, service
startup, baseline acceptance, or cleanup.

Live entry points **fail**, rather than skip, when their configuration is absent:

| Target | Required environment |
| --- | --- |
| `make live-http` | `MINDMESH_ACCEPTANCE=isolated`, `MINDMESH_API_URL` |
| `make live-pg` | HTTP requirements plus `MINDMESH_DB_FIXTURES=allow` and all three role URLs below |
| `make live-agents` | Same isolated HTTP/PG prerequisites; real agent migration and MCP endpoint required |
| `make live-fast-track` | Same isolated HTTP/PG prerequisites; runs `TestLiveMembers` and `TestLiveFastTrackRequests` with the race detector |
| `make live-cli` | Same isolated HTTP/PG prerequisites plus `MINDMESH_CLI_BINARY`, an absolute executable path |
| `make acceptance` | All HTTP/PG requirements; runs auth HTTP, PostgreSQL, agents/MCP, then members/Fast Track, serialized even under `make -j` |
| `make live-rate-login` / `make live-rate-register` | HTTP requirements plus `MINDMESH_RATE_LIMIT_ATTEMPTS=1..1000`; run separately with fresh limiter state |

Go must be available; API/PostgreSQL must already be running and migrated.
Missing services/invalid URLs fail in the actual test, not as a skip. No `psql`
or Docker CLI is needed by the pgx-based harness itself. PostgreSQL still must
exist externally. The Makefile prints missing variable **names**, not secret
values. `make live-pg` requires the unrelated-role URL even though direct Go
invocation permits that test to skip.

Coordinator root integration should delegate to:

```sh
make -C tests/integration acceptance
```

Do **not** label `make -C tests/integration test` as completed acceptance.
The auth rate-limit phases remain separate from `acceptance` because they
saturate a peer limiter and require an operator-controlled reset between phases.
The agent suite does exercise its own newly created agent's per-agent limiter;
that cannot throttle other agents. CLI remains a separate target because it
requires a built binary. Browser/native, outage, and Docker evidence also remain
separate. See [Agent and CLI acceptance](agent-acceptance.md).

Make entry-point verification (2026-12-07): `make`, `make test`, and `make vet`
passed locally. Eight negative preflight cases rejected missing opt-in/API URL,
missing fixture opt-in or each of the three role URLs, missing rate budget,
and an over-limit budget. Each returned nonzero before any Go test/live request;
a credential sentinel supplied to those cases did not appear in diagnostics.
No live HTTP/PostgreSQL run was performed during that preflight verification.
Subsequent live evidence is recorded in the review documents. This QA branch's default shared
replacement still references foundation code, so diagnostic `FINDING` logs from
`make test` do not reopen the fixes independently verified against `b393a46`;
see `review-auth-acceptance.md` for the temporary-modfile fix evidence.

Go is pinned to 1.27.2. The module consumes `mindmesh.local/shared` through
`replace ... => ../../packages/go`. Coordinator may add this module to root
`go.work`; `GOWORK=off` keeps these commands independently reproducible.
pgx v5.7.6 is pinned for direct database checks and MCP Go SDK v1.9.0 for
protocol/stdio checks; no HTTP test framework is used.

## Real HTTP phase

Prerequisites:

- API built from integrated reviewed branches, migrated isolated PostgreSQL.
- API configured with `MINDMESH_REGISTRATION_ENABLED=true`; API clock within
  60 seconds of test host clock.
- Registration/login limiter configured with sufficient capacity for the normal
  suite (allow at least 100 attempts), then reset/restarted for the dedicated
  rate-limit phase. Do not disable the limiter in the released application.
- HTTPS with normal certificate validation, or a loopback development API.
  Tests do not disable TLS verification or follow redirects.

Set these on the **API process**, not merely in the test runner's environment:

```sh
MINDMESH_REGISTRATION_ENABLED=true
MINDMESH_REGISTER_RATE_PER_MINUTE=1000
MINDMESH_LOGIN_RATE_PER_MINUTE=1000
```

These are the coordinator's normal-acceptance settings. Backend defaults are
5 registration and 10 login attempts per minute per peer address; those defaults
are too low for the combined normal suite. The raised limits do **not** provide
rate-limit enforcement evidence.

Provide configuration through environment, without checking secret env files
into Git, embedding passwords in shell history, or recording environment dumps.

```sh
export MINDMESH_ACCEPTANCE=isolated
export MINDMESH_API_URL=http://127.0.0.1:8080
make live-http
```

Normal suite verifies:

- Health/readiness JSON, exact registration status, UUID metadata, normalization,
  admin-only role, UTC expiry, safe session response and truthful array envelope.
- Same email in two tenants with independent passwords, generic login errors
  for unknown tenant/account/wrong password, and correct tenant after login.
- Duplicate slug and two concurrent registrations: exactly one `201`, one `409`.
- Missing/malformed/duplicate bearer headers, cookie-only auth rejection,
  foreign header ignored, foreign query override rejected.
- Exact empty logout `204`, revoked token rejected for session/inbox/logout,
  other tenant unaffected; new login works.
- Malformed/null/array/trailing JSON, unknown and case-mismatched fields, wrong
  media type, 16-KiB limit, UTF-8 and byte-length limits, control/name/email/slug
  validation, and JSON bodies rejected on no-body protected endpoints.
- Valid 12/128 UTF-8-byte password boundaries, with significant whitespace.

Rate limiting is intentionally a separate disruptive run. Use fresh API limiter
state with the **default** registration/login limits (5/10 per minute per peer),
not the raised normal-acceptance values, and reset between the two probes:

```sh
export MINDMESH_RATE_LIMIT_ATTEMPTS=30
make live-rate-login
# Reset only this disposable deployment's limiter before the registration phase.
make live-rate-register
unset MINDMESH_RATE_LIMIT_ATTEMPTS
```

These phases check login and registration limiting, `429 RATE_LIMITED`, positive
integer `Retry-After`, and safe errors. Registration repeatedly submits one slug:
at most one tenant is created before duplicate-slug attempts fill the limiter.
No sleeps, unbounded brute-force loop, or automatic retry. These are intentional
bounded security probes, not application retry behavior.

## Direct PostgreSQL phase

Use the **same** isolated database as the API, with three separately supplied
connection URLs:

- `MINDMESH_RUNTIME_DATABASE_URL`: exact restricted API login.
- `MINDMESH_ADMIN_DATABASE_URL`: fixture-only credential able to inspect records,
  expire this suite's tokens, and temporarily grant/assume the runtime role
  within a transaction. Never pass this URL to the API runtime container.
- `MINDMESH_UNRELATED_DATABASE_URL`: precreated unrelated least-privilege login
  with **CONNECT only**, which must not access the auth schema/functions.
  Optional configuration causes direct Go invocation of that particular test
  to skip, not to pass; Make live targets require it.

The migration revokes all database privileges from `PUBLIC`. Without an explicit
CONNECT grant, an unrelated login is refused before function probes can run.
Create the isolated fixture through the fixture administrator, for example:

```sql
CREATE ROLE mm_unrelated LOGIN PASSWORD '<securely-supplied-fixture-password>';
GRANT CONNECT ON DATABASE mindmesh TO mm_unrelated;
```

Use the actual disposable database name and supply its password securely;
the string above is a placeholder, not a development credential. Grant **no**
schema USAGE, function EXECUTE, role membership, or table permissions. This
allows the login to connect so the existing hard `42501` auth-call denials are
exercised. Coordinator also observed connection refusal without CONNECT;
that stronger database-entry restriction does not replace the execution checks.

Do not include values in test reports. The fixture URL's powers are intentionally
different from the role whose RLS behavior is tested.

```sh
export MINDMESH_DB_FIXTURES=allow
# Supply all three URLs securely in this shell before running.
make live-pg
```

Checks:

- Actual runtime login is non-superuser/non-owner/`NOBYPASSRLS`, without
  `CREATEROLE`/`CREATEDB`; required tables have enabled/forced RLS.
- Registration produces one tenant/admin/session; a duplicate does not increase
  those fixture cardinalities.
- Runtime metadata reads see only the selected tenant; missing and malformed
  context fail closed. Max-one-connection pgx pool forces physical reuse after
  alternating tenant commit/rollback transactions and context-free transactions.
- Runtime cannot directly read a password hash even inside its own tenant.
- Fixture transaction temporarily grants `UPDATE`/`DELETE` column/table
  privileges, assumes the actual runtime role, checks a positive own-row update,
  zero-row foreign update/delete and context-free update, and rejects tenant
  reassignment via `WITH CHECK`. Transaction rollback restores ACLs and data.
  **This is policy testing with fixture grants, not proof that production runtime
  possesses write grants.** If policies intentionally exclude all runtime writes,
  the positive control will fail: coordinator must resolve this coverage design
  before interpreting that as an application vulnerability.
- Cross-tenant and nonexistent user/tenant pairs cannot issue sessions. Invalid
  digest length and past expiry cannot issue; invalid digest cannot resolve.
  PUBLIC execution ACLs are absent on every frozen
  signature; runtime can execute, cannot assume function owners; owners are
  non-login/non-superuser/`NOBYPASSRLS`; `search_path` is pinned with `pg_temp` last.
- A real unrelated login receives `42501` when invoking each function. Each
  negative call runs in a rolled-back transaction even if unexpectedly accepted.
- Expire exactly one freshly created session using SHA-256 of its private token;
  session/inbox/logout must all return `401`. No global time manipulation.

Schema mapping confirmed by the coordinator's run against backend `1da6eff`:
`app.tenants(id,slug)`, `app.users(id,tenant_id,name,password_hash)`,
`app.sessions(tenant_id,token_hash,expires_at)`, and GUC `app.tenant_id`.
QA fix `35a55a4` replaces the original incorrect `public` fixture references,
including dynamic count queries and regclass inspection. No backend schema,
frozen contract, or security policy was changed.

Coordinator-run evidence: original harness `22dc579` passed HTTP 4/4 but failed
PostgreSQL 2/3 because of the schema assumption and missing unrelated CONNECT
grant. A scratch copy with exactly these fixture corrections passed all seven
normal live tests, including the rollback-only runtime write-policy positive
control. API log scan reportedly found zero occurrences of any password.
This was a **host-run real Go API and user-space PostgreSQL 18.7**, migrated
with `mindmesh-api migrate`, not Docker and not the desktop bridge/native app.
QA did not rerun those live services in this worktree; see
`review-auth-acceptance.md` for provenance and remaining checks.

### Remaining database coverage

Do not overstate the first harness:

- Concurrent-race cardinality and injected mid-registration rollback still need
  independent database observations/fault fixture beyond HTTP status checks.
- Foreign insert and full sessions-table direct read/write matrix, cross-tenant
  foreign-key rejection isolated from RLS rejection,
  owner-role policy/ACL least-privilege details, schema creation privileges and
  complete function body review remain for integrated verification.
- Backend feature tests must provide their own full migration/rollback/RLS/auth
  coverage. QA evidence supplements rather than replaces it.

## Browser, bridge, and native review plan

The plan/contract's Playwright boundary is authoritative: a test-only injected
adapter exercises React; it is not the remote API or native Wails IPC.

1. Frontend supplies exact pinned browser/fonts/viewports and commands, plus
   reviewed baseline screenshots for register/login/Fast Track and loading/error
   states. Review keyboard/focus, labels, disabled submits, recoverable errors,
   duplicate slug, bad credentials, expiry, logout, and correct workspace text.
   Do not automatically approve generated snapshots.
2. Inspect production bundle/build configuration and generated Wails bindings
   for absence of browser adapters, token fields, and production auth fallbacks.
   Check browser storage/logs/URLs and safe binding payloads for fixture secrets.
3. Test the **real Go bridge** against API/PostgreSQL: register/login -> validated
   session + inbox; token stays private; server origin change clears auth;
   expired/revoked sessions clear auth; failed logout clears local auth but
   reports unconfirmed server revocation; outages never grant access.
4. Native smoke on a supported GUI host: open actual Wails app, select server,
   register two isolated workspaces with same email/different passwords, enter
   correct empty Fast Track, logout/login, disconnect server, verify errors and
   guarded access. Restart app requires login. Record OS/toolchain, exact build,
   screenshots, result, and limitations separately from browser automation.

GTK/WebKit absence means step 4 is **blocked**, never “passed by Playwright”.
No native bridge tests have been implemented or run in this QA module yet.

## Outage, Docker, and release checks still required

In a disposable coordinator-run environment, stop only the test API/database:
health remains live during DB loss; readiness returns safe `503 NOT_READY`;
auth calls cannot succeed; migration failure prevents readiness; graceful
shutdown and API restart preserve database records. Restore services explicitly.
Do not stop shared services, remove volumes, or run these fault checks implicitly.

Review multi-stage/non-root API image, loopback published ports, explicit
migration dependency/readiness probes, no migration credentials in API env/image,
and no secrets in API/desktop/PostgreSQL logs. A local Go test cannot attest Docker
reproducibility or production artifact contents.
