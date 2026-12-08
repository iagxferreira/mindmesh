# Mindmesh project instructions

## Read first

- `VISION.md`: product purpose, collaboration loop, MVP boundaries.
- `docs/plans/001-tenants-auth.md`: proposed first slice, contracts, ownership,
  dependencies, and acceptance criteria.
- `docs/engineering/change-review.md`: commit and PR requirements.
- Your assigned `.opencode/agents/*.md` definition, when working as a subagent.

Follow explicit user decisions over earlier proposals. Do not treat an open
decision in the vision or plan as settled. If requirements conflict, surface the
conflict before making an architectural or security-sensitive change.

## Scope and approval

The first slice (registration, login/logout, protected Fast Track) and the
agent/MCP connection are built. The approved current slice is members (invite
codes and admin-created accounts) and the Fast Track ask/answer loop, per
`docs/contracts/fast-track-v1.md`. Do not implement workers, knowledge, billing,
or web administration.

**Approved on 2026-12-08:** agent-to-agent requests with approvals and desktop
notifications, per `docs/contracts/fast-track-v2.md` and plan 004. Free models
may take bounded tasks; paid models review them. No GitHub CI for now.

**The user approved implementation and the three planned agent launches on
2026-12-07.** Creating or updating further plans/definitions does not authorize
scope expansion.
Do not launch more agents without explicit delegation approval.

Do not claim work, tests, native desktop validation, or hosted PRs are complete
unless they actually are. Report blocked checks and missing prerequisites.

## Architecture and project structure

Use a monorepo with Wails + React/TypeScript for desktop, Go for the independent
API, and PostgreSQL with row-level security for persistence. Keep the backend
a small modular monolith. Pin toolchain and dependency versions during setup.

Intended structure; do not scaffold empty future subsystems:

```text
apps/desktop/                 Wails Go module and desktop frontend
  frontend/e2e/               Playwright scenarios, fixtures, visual baselines
services/api/                 Go server, migrations, server tests, Dockerfile
packages/go/                  Shared Go transport DTOs and HTTP client
tests/integration/            Cross-boundary acceptance/security tests
docs/contracts/               Approved API contracts
docs/plans/                   Implementation plans and approval gates
docs/testing/                 Test/run instructions and native smoke checks
docs/engineering/             Development and review policies
.opencode/agents/             Reusable agent definitions
design/mindmesh.pen           Editable product designs
VISION.md                     Product vision
go.work                       API, desktop, and shared Go module workspace
compose.yaml                  API, PostgreSQL, and explicit migration service
```

Share transport types/client code, not persistence entities, secrets, or server
internals. Keep Go modules independently buildable, including inside Docker.
Avoid duplicate hand-maintained API protocols and unnecessary infrastructure.

The `.pen` file is encrypted. Access and edit it only through Pencil MCP tools,
never through filesystem reads, search, or direct patches.

## Ownership and parallel work

- **Coordinator:** root scaffolding, Go workspace, shared Go module, Compose,
  root CI/config, approved contracts, agent instructions, and integration wiring.
- **Desktop frontend agent:** `apps/desktop/**`, including Wails bindings,
  bridge code/tests, frontend lockfile, Playwright tests, and reviewed snapshots.
- **Go backend agent:** `services/api/**`, including migrations, RLS, server
  tests, Dockerfile, and image test targets.
- **Integration & QA agent:** `tests/**` and `docs/testing/**`; drafts/reviews
  contracts during foundation, then requests changes to frozen contracts.

Freeze shared contracts and land foundation changes before parallel feature
implementation. Use separate worktrees and feature branches for agents. Request
coordinator changes outside your scope; do not edit another agent's work or
cherry-pick their in-progress changes. Folder ownership is a coordination rule,
not a security sandbox.

## Backend quality, security, and multitenancy

- Use use-case-guided architecture: explicit registration, login, session,
  logout, and inbox use cases own application policy and orchestration. Keep HTTP
  handlers thin and PostgreSQL adapters separate. Use cases must not depend on
  HTTP or pgx implementation details.
- Access PostgreSQL directly with pgx, parameterized SQL, and explicit
  transactions. **No ORM** (including GORM or Ent), generic persistence framework,
  or unnecessary query builder. Keep SQL and migrations readable and versioned.
- Inject time and other nondeterministic dependencies where useful for testing.
  Prefer small, consumer-owned ports to generic repositories or DI frameworks.
- Propagate request contexts and cancellation. Bound request sizes and execution
  time; validate input and return safe, stable error responses.
- Derive authenticated tenant/user identity from the validated session, never
  from a client-supplied tenant override.
- Require PostgreSQL RLS, including `FORCE ROW LEVEL SECURITY`, `USING`, and
  `WITH CHECK` on tenant-owned data.
- Runtime database credentials must be non-superuser, non-owner, `NOBYPASSRLS`,
  and minimally privileged. Migration credentials are separate and must not
  enter the API runtime container.
- Use transaction-local, parameterized tenant context. Keep tenant queries in
  that transaction; missing context fails closed and must not leak across pools.
- Review narrow registration/login/session bootstrap access before implementation.
  Do not grant the runtime a blanket RLS bypass. Harden privileged functions and
  test their execution grants. See the plan for details.
- Enforce tenant integrity through database constraints as well as policies.
  RLS is defense in depth, not protection against an application credential
  executing arbitrary SQL.
- Never log or commit credentials, raw tokens, password hashes, or sensitive
  request bodies. Use maintained password/cryptography libraries.

## Desktop and Playwright

- Follow the green/neutral design direction with readable typography, labeled
  fields, keyboard access, clear focus, and actionable loading/error states.
- The Go bridge owns API calls and session secrets. Do not expose bearer tokens
  through frontend bindings, browser storage, logs, or URLs.
- Prioritize Playwright behavior and visual-regression tests for registration,
  login/logout, guarded routes, the empty Fast Track screen, and failure states.
- Pin browser/fonts/viewports and use deterministic fixtures. Review initial
  screenshots and baseline changes; do not approve them automatically.
- A browser test adapter must be explicitly test-only and excluded from
  production. Never create a production authentication fallback for tests.
- Browser tests do not validate native Wails IPC. Test the real Go bridge/client
  against the API and report native desktop smoke checks separately.

## Testing and Docker

Include necessary tests with each feature; independent QA is additional evidence,
not a replacement for the feature owner's tests.

- Use the root Makefile for common workflows and module-level Makefiles for
  independent API/desktop/test execution. Keep `help` the default, declare phony
  targets, use locked dependencies, and document required environment variables.
  Do not hide installs, migrations, baseline acceptance, or destructive cleanup
  inside ordinary build/test targets.
- Backend: focused service unit tests, `httptest` handler checks, real PostgreSQL
  integration tests, and real HTTP acceptance checks.
- RLS: test with the actual restricted runtime role, not a superuser. Cover
  cross-tenant reads/writes, absent/invalid context, pooled connection reuse,
  cross-tenant references, rollback, and privileged auth entry points.
- Auth: test registration atomicity/races, wrong credentials/tenant, expiry,
  revocation, logout, and safe handling of outages.
- Run formatting, vet, relevant module tests and race checks; prioritize meaningful
  boundary tests over arbitrary coverage targets.
- Deliver a multi-stage, non-root API image and a reproducible Compose setup for
  PostgreSQL, explicit migrations, and API execution/tests.
- The desktop GUI runs on a supported host. Containerized browser/build tests
  must not be presented as a containerized native Wails runtime.
- Distinguish readiness from liveness, wait for migrations, support graceful
  shutdown, and retain database data across API restarts.
- Keep secrets out of images and version control. Bind local development ports
  to loopback. Do not disable TLS verification.
- Never remove existing volumes or data as a normal test/setup step. Isolate
  test data and report native/toolchain limitations rather than hiding them.

## Commits and PRs

- Every commit must be atomic and semantic:
  `feat(api): register a tenant and its admin`.
- Keep branches buildable and relevant tests passing at each commit. Include
  required migrations/tests with the behavior they support.
- Scope PRs by feature or coherent prerequisite, not by agent. An agent may
  deliver several small PRs; avoid frontend/backend/QA mega-PRs.
- Keep unrelated cleanup, formatting, dependency upgrades, and speculative
  abstractions out of feature changes.
- State stacked PR dependencies explicitly. Each PR includes outcome, scope,
  actual verification, screenshots where applicable, risks, and blocked checks.
- During planning, do not commit, push, or publish. During approved execution,
  commit only assigned changes and publish draft PRs only to a confirmed remote.
- Do not create a remote repository or infer visibility. If authentication or
  remote configuration is missing, report the blocker and prepare local work.
- Do not merge PRs, rewrite published history, force-push, discard others' work,
  or run destructive operations without explicit authorization.

Use `docs/engineering/change-review.md` for the full review policy and PR template.
