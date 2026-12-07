# Independent first-slice acceptance

Scope: frozen `docs/contracts/auth-v1.md`, foundation `37b9a2e`. QA owns this
harness, not feature tests. No schema reset, `DROP`, `TRUNCATE`, volume deletion,
automatic server startup, or fixture cleanup is performed. Run only against a
disposable isolated deployment; uniquely named QA tenants remain for inspection.
Never point these commands at a shared pilot/production server.

## Evidence boundaries

| Layer | What it proves | Current evidence |
| --- | --- | --- |
| Local Go diagnostics | Shared client behavior against controlled HTTP responses; harness compiles | Executed; findings below |
| Real HTTP API + PostgreSQL | Actual auth contract, races, tenant identity and revocation | Blocked: no running API/PostgreSQL |
| Direct PostgreSQL | Runtime-role RLS, pooled reuse, privileged functions, fixture expiry | Blocked: PostgreSQL unavailable |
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
GOWORK=off go test -v ./...
GOWORK=off go vet ./...
GOWORK=off go test -race ./...
```

Go is pinned to 1.27.2. The module consumes `mindmesh.local/shared` through
`replace ... => ../../packages/go`. Coordinator may add this module to root
`go.work`; `GOWORK=off` keeps these commands independently reproducible.
pgx v5.7.6 is pinned for direct database checks; no HTTP test framework is used.

## Real HTTP phase

Prerequisites:

- API built from integrated reviewed branches, migrated isolated PostgreSQL.
- Registration enabled; API clock within 60 seconds of test host clock.
- Registration/login limiter configured with sufficient capacity for the normal
  suite (allow at least 100 attempts), then reset/restarted for the dedicated
  rate-limit phase. Do not disable the limiter in the released application.
- HTTPS with normal certificate validation, or a loopback development API.
  Tests do not disable TLS verification or follow redirects.

Provide configuration through environment, without checking secret env files
into Git, embedding passwords in shell history, or recording environment dumps.

```sh
export MINDMESH_ACCEPTANCE=isolated
export MINDMESH_API_URL=http://127.0.0.1:8080
GOWORK=off go test -count=1 -v -run '^TestLive(AuthLifecycle|UnauthenticatedAndStrictJSON|RegistrationRace|PasswordBytesAndWhitespace)$' .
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

Rate limiting is intentionally a separate disruptive run. Start with a fresh
limiter configured to trip within the chosen bounded budget:

```sh
export MINDMESH_RATE_LIMIT_ATTEMPTS=30
GOWORK=off go test -count=1 -v -run '^TestLiveRateLimit$' .
# Reset only this disposable deployment's limiter before the registration phase.
GOWORK=off go test -count=1 -v -run '^TestLiveRegistrationRateLimit$' .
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
  that must not execute auth functions. Optional configuration causes that
  particular test to skip, not to pass.

Do not include values in test reports. The fixture URL's powers are intentionally
different from the role whose RLS behavior is tested.

```sh
export MINDMESH_DB_FIXTURES=allow
# Supply all three URLs securely in this shell before running.
GOWORK=off go test -count=1 -v -run '^TestLive(PostgresIsolationAndExpiry|BootstrapPrivileges|UnrelatedRoleDenied)$' .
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

Schema adapter assumptions to confirm against completed migrations:
`public.tenants(id,slug)`, `public.users(id,tenant_id,name,password_hash)`,
`public.sessions(tenant_id,token_hash,expires_at)`, and `app.tenant_id`.
The GUC and function signatures are frozen; physical table/column assumptions
need backend confirmation. Adapt only QA fixtures, never frozen contracts
or another owner's SQL.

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
