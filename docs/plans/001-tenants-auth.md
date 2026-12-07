# First slice: tenants, authentication, and Fast Track

Status: **APPROVED for implementation on 2026-12-07. Foundation in progress.**

## Outcome

A user can point the desktop app at a Mindmesh server, register a workspace,
sign out, log back in, and reach that workspace's Fast Track screen.
Data survives a server restart. Authentication and tenant boundaries are enforced
on the server, not only through frontend routes.

This is the foundation slice, not the full collaboration-loop MVP.

## Approved initial decisions

| Area | Simple first version |
| --- | --- |
| Desktop | Stable Wails release, React, TypeScript; pin versions at foundation setup |
| Server | Independently runnable Go HTTP API, modular monolith |
| Backend architecture | Use-case-guided application code with thin HTTP and PostgreSQL adapters |
| Database | PostgreSQL, SQL migrations; local development through Docker Compose |
| Database access | Direct pgx and explicit parameterized SQL/transactions; no ORM |
| Tenant isolation | Application checks plus enforced PostgreSQL row-level security |
| Repository | Monorepo with a Go workspace linking API, desktop, and shared Go contracts/client |
| Frontend testing | Playwright behavior and visual-regression tests, plus bridge integration checks |
| Server delivery | Multi-stage Docker image; API + PostgreSQL + explicit migration job in Compose |
| Tenant terminology | “Workspace” in the interface; `tenant` in API/storage |
| Registration | Workspace name + slug, admin name, email, password; creates tenant and admin together |
| Identity | Tenant-scoped accounts; unique normalized email within each tenant |
| Login | Server URL + workspace slug + email + password |
| Passwords | Argon2id using a maintained library; proposed minimum 12 characters |
| Sessions | Random opaque bearer tokens, hashed in PostgreSQL, proposed fixed 24-hour expiry |
| Desktop session storage | Go bridge memory only; login required after app restart |
| Registration policy | Open registration for local/development; explicit server setting for other deployments |
| First destination | Protected Fast Track shell with the real tenant/user and a truthful empty inbox |

These initial decisions were approved with the implementation launch. In particular, the
current design's login needs a workspace identifier, and registration is a new
screen. Persistent desktop login and invitations are deliberately deferred.

An account belongs to one tenant in this slice. The same email can register
independent accounts in different tenants. Global identities, multi-workspace
membership, and tenant switching can be introduced later with an explicit migration.

## Three agents

| Agent | Model | Ownership |
| --- | --- | --- |
| `desktop-frontend` | `openai/gpt-6.1-sol-fast` | `apps/desktop/`: frontend, Wails bridge, Playwright tests and baselines |
| `go-backend` | `openai/gpt-6.1-sol-fast` | `services/api/`: HTTP API, database, migrations, server tests |
| `integration-qa` | `openai/gpt-6.1-sol-fast` | `tests/`, `docs/contracts/`, `docs/testing/`: contract and acceptance verification |

Quota update, 2026-12-07: Claude reached its limit. All three agent definitions
and existing sessions now use GPT-6.1 Sol Fast. Backend hardening and acceptance
test work resumed in their existing worktrees; the completed desktop stays idle.

The coordinator owns root scaffolding, shared configuration, launch decisions,
and integration fixes spanning ownership boundaries. Agents must request changes
outside their assigned paths. Shell commands require approval in the agent
definitions; path ownership is a coordination rule, not a security sandbox.

The project began with the vision, designs, and planning/agent files. Git was
initialized after implementation approval.
The requested delivery is separate agent worktrees and feature-scoped, reviewable
PRs, with atomic Conventional Commits. Follow `docs/engineering/change-review.md`.
No commits, pushes, remote repository creation, or PRs happen during planning.
The Git host, repository remote, and credentials must be confirmed before
publishing PRs; do not infer public visibility or create a remote automatically.

## Intended structure

```text
apps/desktop/          Wails Go module + React/TypeScript frontend
  frontend/e2e/        Playwright scenarios, fixtures, reviewed visual baselines
services/api/          Server Go module, migrations, backend tests
  Dockerfile           Multi-stage API runtime and test targets
packages/go/           Shared Go module: API DTOs and desktop HTTP client
docs/contracts/        Agreed API shapes and errors
docs/testing/          Local and native acceptance instructions
tests/integration/    Cross-boundary API/bridge/security acceptance tests
go.work               Local Go module workspace
compose.yaml          API, PostgreSQL, explicit migration service
README.md             Setup, configuration, and run commands
```

No Next.js application, shared UI package, message broker, or deployment platform
is needed for this slice. Avoid scaffolding empty future subsystems.

Share transport DTOs and the Go HTTP client between API and Wails as appropriate,
not database models, password hashes, or server internals. The shared HTTP client
need only be consumed by desktop and tests. Keep server logic independent from it.
TypeScript frontend types derive from Wails bindings or the approved DTO contract;
do not introduce a second hand-maintained API protocol. All Go modules use
compatible pinned Go versions and build reproducibly outside a developer's
local workspace, including inside Docker.

## Phase 0 — foundation and contract

**Coordinator + Integration & QA; no parallel feature implementation yet.**

1. Inspect Go, Node, Docker, and native Wails/Linux build dependencies.
2. Choose and pin the stable Wails version and supported Go/Node versions.
3. Initialize Git, module boundaries, local Compose skeleton, `.gitignore`,
   `.dockerignore`, and safe `.env.example` files without real secrets.
4. Integration agent drafts the contract below, including validation, status
   codes, response payloads, and stable error codes.
5. Coordinator reviews and freezes the contract, shared Go DTO/client signatures,
   Wails testing seam, and the database RLS/bootstrap design before parallel work.
6. Land narrowly scoped foundation PRs for scaffolding and contracts, then branch
   agents from the agreed foundation commit. Agree CI commands before features.

Native toolchain gaps are reported explicitly; they must not be silently replaced
by browser-only validation.

### Initial API surface

| Method | Path | Behavior |
| --- | --- | --- |
| GET | `/healthz` | Server liveness; no sensitive configuration |
| POST | `/v1/auth/register` | Atomically create tenant/admin/session |
| POST | `/v1/auth/login` | Authenticate within a tenant |
| GET | `/v1/auth/session` | Validate session; return safe user, tenant, and role metadata |
| POST | `/v1/auth/logout` | Revoke the current session |
| GET | `/v1/fast-track/requests` | Authenticated, tenant-scoped list; initially empty |

Proposed request fields:

- Register: `tenantName`, `tenantSlug`, `name`, `email`, `password`.
- Login: `tenantSlug`, `email`, `password`.
- Successful register/login: `token`, `expiresAt`, safe `user` and `tenant`.
- Errors: `{ "error": { "code": "...", "message": "...", "fields": {} } }`;
  `fields` is optional and must never echo passwords.

Protected calls use `Authorization: Bearer <opaque token>` from the desktop Go
bridge. React never receives the token. Protected endpoints derive tenant
identity from the session, with no client-selected tenant override.

The empty requests endpoint must still enforce authentication and tenant scope.
Because no real inbox records exist yet, do not claim that its empty response
alone proves future request-record isolation.

### Storage

- `tenants`: ID, display name, normalized unique slug, timestamps.
- `users`: ID, tenant ID, display name, normalized email, password hash,
  role (`admin` initially), timestamps; unique `(tenant_id, email)`.
- `sessions`: token hash, user/tenant references, expiry and creation times.
  Use database constraints or a user-derived join to prevent mismatched identities.

Registration is one transaction. Validate input lengths, slug syntax and
normalization, email normalization, and password limits. Review Argon2id cost
settings against the actual runtime. Login errors must not reveal whether the
tenant, email, or password was wrong.

Use basic bounded login/registration rate limiting, database constraints for
uniqueness races, HTTP timeouts, TLS outside loopback development, and no secret
logging. No JWT, refresh-token flow, or permissive browser CORS is required.

### PostgreSQL RLS: required, not optional

- Enable and force RLS on tenant-owned tables, including users and sessions;
  apply equivalent protection to tenant metadata and any future tenant records.
- Runtime DB connections use a dedicated non-superuser, non-owner role with
  `NOBYPASSRLS`, no DDL rights, and minimum table/function privileges. Migrations
  use a separate privileged credential that is never mounted into the API runtime.
- Derive tenant identity from a validated session. Set transaction-local context
  using parameterized `set_config(..., true)` calls inside a transaction; run every
  tenant query in that same transaction. Never use pooled connection-wide tenant
  settings or trust a tenant header/ID supplied by the frontend.
- Policies need both `USING` and `WITH CHECK`: foreign rows must be invisible,
  foreign writes must fail, and absent context must fail closed. Use composite
  constraints/foreign keys to prevent cross-tenant references as well.
- Registration, credential lookup, and session-token resolution happen before a
  normal authenticated context exists. Design narrowly scoped bootstrap/auth
  functions during Phase 0; do not solve this by giving the runtime role a general
  RLS bypass. If using `SECURITY DEFINER`, pin `search_path`, schema-qualify
  objects, revoke `PUBLIC` execution, use a dedicated non-login owner with only
  explicitly reviewed privileges/policies, and expose only the minimum result.
  Document and test every intentional privileged entry point.
- A tenant GUC is trusted application context, not an unforgeable identity.
  RLS defends against accidental missing filters; it does not make arbitrary SQL
  execution through a compromised application credential safe.

Real PostgreSQL tests must run as the runtime role, exercise both tenants, and
prove read/write/update/delete isolation, missing-context behavior, invalid
context, cross-tenant references, pooled-connection reuse, transaction rollback,
and restricted role privileges. Test auth bootstrap functions separately.
Do not replace these checks with SQLite or a mocked repository.

### Testable Go backend

Keep a small, explicit dependency structure:

```text
HTTP transport -> application use cases -> consumer-owned persistence ports
                          |                           |
                 clock / token / hasher        pgx + explicit SQL
```

Inject dependencies at the application boundary, use small interfaces only where
they help testing, and avoid a generic repository framework or DI container.
Handlers parse/validate/map HTTP errors; explicit `RegisterTenant`, `Login`,
`GetSession`, `Logout`, and `ListFastTrackRequests` use cases own workflow
decisions. PostgreSQL adapters implement consumer-owned ports and own SQL and
transaction-bound RLS context. Use cases do not import HTTP/pgx details. Use
direct pgx queries, not GORM, Ent, or another ORM. No generic persistence or DI
framework is needed. Accept `context.Context`
for request cancellation and propagate errors without leaking internal details.

Tests:

- Pure use-case unit tests with controlled time and narrowly faked dependencies
  for expiry, failure handling, and workflow decisions.
- `httptest` handler tests for validation, auth headers, status/error contracts,
  bounded request bodies, and safe response metadata.
- PostgreSQL integration tests for migrations, hashes/sessions, constraints,
  registration rollback/races, RLS, and restricted credentials.
- At least one real HTTP API + PostgreSQL acceptance run covering registration,
  logout, login, tenant isolation, and the authenticated empty inbox.
- Run formatting, `go vet`, module tests, and appropriate `go test -race` targets.
  Do not chase an arbitrary coverage percentage instead of testing boundaries.

### Docker execution

- Build the server with a pinned Go builder stage and a minimal non-root runtime
  image. Include CA certificates, a read-only-compatible filesystem where
  practical, configurable listen address/port, and graceful SIGTERM handling.
- Compose starts PostgreSQL with a persistent volume and a health check.
  A one-shot migration service runs before the API is considered ready.
  Migration credentials belong only to that service, not the API container.
- Distinguish liveness (`/healthz`) from readiness (`/readyz`, checks required
  database connectivity and migration state without leaking details).
- Provide documented commands to build, migrate, run, and execute tests in
  containers. Include a test target/service that exercises real PostgreSQL and
  RLS using isolated test data and the restricted runtime role.
- Bind development ports to loopback and use a container network for database
  access. HTTP inside local Compose is development-only; document TLS termination
  for any non-loopback deployment. No secrets in image layers or committed envs.
- Verify clean startup, database persistence after API restart, migration failure
  preventing readiness, and graceful shutdown. Never remove existing data volumes
  as part of ordinary run/test commands.

## Phase 1 — parallel implementation

### Desktop frontend

- Scaffold Wails + React/TypeScript within its assigned directory.
- Keep the existing green/neutral visual direction; use readable labels and type.
- Add server connection selection and a workspace registration screen.
- Adapt login to require workspace slug; link registration and login.
- Implement a typed Go HTTP client and a narrow Wails authentication bridge.
  Consume the shared `packages/go/` contract/client instead of duplicating it.
- Keep the bearer token in Go memory; expose safe state and actions only.
- Validate server URLs: HTTPS normally, HTTP only for loopback development;
  never disable certificate verification. Avoid putting secrets in URLs.
- Guard Fast Track entry with a validated session and load its real empty inbox.
- Add logout and return to login on session expiry.
- Cover validation, disabled submit/loading, unavailable server, expired
  session, invalid credentials, duplicate slug, and empty inbox states.
- Prioritize Playwright tests for registration, login, logout, protected routing,
  empty Fast Track, keyboard interaction, and actionable errors.
- Add visual screenshot checks for registration/login/Fast Track and key error/
  loading states at agreed desktop viewport sizes. Pin browser/fonts, make data
  and time deterministic, and require review for the first baselines and updates.
- Use a test-only injected Wails adapter to exercise the real React UI in a
  browser. Keep it out of production bundles: no browser fallback that bypasses
  authentication. These tests do not prove native IPC or live server auth.
- Test the real shared HTTP client and desktop bridge against the API separately,
  then perform a native Wails smoke check. Make the testing boundaries explicit.

### Go backend

- Scaffold server configuration, health endpoint, migrations and PostgreSQL access.
- Implement atomic registration, login, session lookup, and logout.
- Enforce tenant-scoped authentication and a protected empty inbox endpoint.
- Implement password hashing, opaque token generation/hashing, expiry,
  input validation, request limits, and basic auth rate limiting.
- Add tests for successful and failed auth, transaction rollback, uniqueness
  races, tenant isolation, session revocation and expiry.
- Implement forced RLS and the separate migration/runtime roles described above.
- Deliver a working Dockerfile and wire its approved Compose service through the
  coordinator. Run handler/service tests and real PostgreSQL/RLS tests in Docker.
- Keep API behavior aligned with the frozen contract.

### Integration & QA

- Prepare cross-boundary tests and local test instructions while features land.
- Review Playwright screenshots, fixture realism, and production exclusion of the
  browser adapter; own independent acceptance and database-role/RLS verification.
- Review the code for contract drift and auth/tenant-boundary errors.
- Do not rewrite another agent's code; return narrowly actionable findings.

## Phase 2 — integrate and verify

**Integration & QA leads; coordinator assigns fixes to the owning agent.**

Acceptance checklist:

- [ ] A clean setup can start PostgreSQL, migrate, run the API, and run desktop.
- [ ] A clean Docker/Compose setup builds and runs the API without a host Go install.
- [ ] The API runs as non-root and cannot use migration credentials or bypass RLS.
- [ ] Readiness fails safely if the database or required migrations are unavailable.
- [ ] Registration creates a tenant, its admin, and a session, then opens Fast Track.
- [ ] Failed registration does not leave an orphan tenant or partial account.
- [ ] Duplicate tenant slugs are handled, including concurrent registrations.
- [ ] Logout revokes the session; the old token cannot access protected endpoints.
- [ ] Login returns the correct tenant/user and opens the correct Fast Track shell.
- [ ] Wrong tenant, wrong password, and unknown account fail without enumeration.
- [ ] Two tenants can use the same email with independent passwords and sessions.
- [ ] Tenant context cannot be changed by supplying a foreign ID in a request.
- [ ] Real PostgreSQL tests prove RLS read/write isolation under the runtime role.
- [ ] Missing tenant context fails closed and cannot leak across pooled connections.
- [ ] Invalid/expired sessions are rejected by the server and clear desktop state.
- [ ] Server outages show recoverable errors and never bypass authentication.
- [ ] Data survives an API restart; in-memory desktop login does not survive app restart.
- [ ] Tokens and passwords are absent from frontend storage, logs, and safe metadata.
- [ ] Automated checks pass, and native Wails smoke results are reported separately.
- [ ] Playwright behavior and reviewed visual checks pass for the agreed UI states.
- [ ] Every commit is atomic and semantic; every PR has one coherent review scope.
- [ ] Every feature PR contains its necessary tests, not a promise of later coverage.
- [ ] Each PR lists its dependencies, tests, blockers, and ownership scope.

Review the implementation with the user before moving beyond this slice.

## Parallel folders, branches, and PRs

| Owner | Folder scope | Parallel work |
| --- | --- | --- |
| Coordinator | Root scaffolding/config/CI, `packages/go/`, approved contracts | Shared prerequisites and requested wiring changes |
| Frontend agent | `apps/desktop/**`, including Playwright, snapshots, lockfile and bridge tests | UI against the frozen contract and test adapter |
| Backend agent | `services/api/**`, including Dockerfile, migrations, unit and PostgreSQL tests | API, persistence and RLS against the frozen contract |
| Integration agent | `tests/**`, `docs/testing/**` | Acceptance harness from frozen contracts, then integrated verification |

After foundation merges, the three agents work in separate Git worktrees.
Frontend and backend implement in parallel; QA prepares acceptance tests against
the frozen contract while those implementations are in progress. QA validates
the combined branches only after they are integrated in a coordinator-owned
integration worktree/branch or merged. Do not have agents cherry-pick each
other's in-progress changes.

Only the coordinator edits root `go.work`, Compose files, root CI/config,
shared `packages/go/`, `.opencode/`, or frozen contracts. Agents request narrow
coordinator patches for wiring. Go sums and frontend lockfiles remain local to
their owning modules. Generated Wails bindings belong to the frontend PR.

During implementation, each agent commits only its own assigned changes using
atomic Conventional Commits. Agents may open multiple feature branches/PRs from
their worktrees; do not turn an agent's whole assignment into one PR.

Proposed review units, refined after foundation without expanding scope:

| Feature PR | Owner | Required verification |
| --- | --- | --- |
| Monorepo/build/test scaffolding | Coordinator | Module and clean build checks |
| Auth contract and shared Go DTO/client | Coordinator, QA reviews | Contract/client tests |
| PostgreSQL tenant schema, RLS and narrow auth bootstrap | Backend | Migration, restricted-role, RLS and transaction tests |
| Registration endpoint | Backend | Atomic registration, duplicate/race, validation and hashing tests |
| Login, session lookup and logout | Backend | Tenant isolation, expiry, revocation and handler tests |
| Containerized API execution | Backend; coordinator owns root wiring | Image, migration/readiness and Compose smoke checks |
| Wails shell and test-only browser adapter | Frontend | Build and adapter production-exclusion tests |
| Desktop registration | Frontend | Form/errors, bridge tests and Playwright visual/behavior checks |
| Desktop login/logout and protected empty Fast Track | Frontend | Session guards, failure paths, bridge and Playwright checks |
| Integrated auth acceptance | QA | Real API/PostgreSQL/bridge flow, native smoke status |

Stack dependent PRs explicitly: endpoint PRs depend on persistence/RLS; desktop
features depend on the Wails shell and shared client. Frontend may exercise a
test adapter before the API lands, but must not claim live acceptance then.
Containerization may be a prerequisite instead of a later PR when it is needed
to run PostgreSQL tests. Every feature includes its own necessary tests; the
QA PR adds independent cross-boundary evidence rather than rescuing untested work.

Publish scoped draft PRs only after the approved remote and authentication are
available. Do not merge without review. Follow the description template in
`docs/engineering/change-review.md`, including actual test results and screenshots.
Do not treat an unreviewed generated screenshot as proof of visual correctness.

Without a remote/authentication, prepare local branches and PR descriptions,
report the publishing blocker, and do not claim hosted PRs exist.

## Explicitly out of scope

- Invitations, member management, tenant switching, and multi-tenant accounts.
- Email verification, password reset, SSO, MFA, persistent desktop credentials.
- Real Fast Track requests, agents/MCP, workers, knowledge, and notifications.
- Billing, advanced RBAC, analytics, log export, configurable retention, web admin.
- Production deployment and a claim of production security readiness.

Self-service registration without verification/reset and process-local rate
limiting are acceptable only for a controlled development/pilot environment.
Review onboarding policy and auth hardening before exposing a public service.

## Launch gate

Creating the agent definitions does **not** start them.

After user approval:

1. Complete Phase 0, review the RLS/bootstrap design, and land the foundation PR.
2. Create separate worktrees and launch frontend and backend agents in parallel.
3. Let Integration & QA prepare tests, then validate the integrated result.
4. Return an acceptance report, outstanding risks, and a runnable local demo.
