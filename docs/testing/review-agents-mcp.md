# QA review: agent credentials and MCP connection

Contract: `docs/contracts/agents-mcp-v1.md` as frozen on `feat/agent-contract`
(`9d24260`). Read-only review; QA changed no other agent's code.

| Area | Branch @ commit | Scope reviewed |
| --- | --- | --- |
| Backend | `feat/api-agents-mcp` @ `ba414bd` (incl. `2936748`, `0133dfb`, `56b217a`) | migration `0002_agents.sql`, use cases, `/v1/agents`, `/mcp`, logging |
| CLI and shared code | `feat/cli-agents` @ `0c300d5` | `apps/cli`, `packages/go/credentials`, `packages/go/client/agents.go` |

**Initial result:** no Critical, High or Medium findings. Historical Low/Info
items are retained below for traceability. **Current coordinator dispositions:**
PROC-001 is explicitly approved by the contract owner (not a blocker);
QA-AG-003/004 are accepted; QA-AG-005/006/007 have coordinator fixes rechecked
below. QA-AG-001/002 were assigned to backend hardening.

## Evidence

All of this ran on the host. Nothing ran in Docker, no native/desktop app was
involved, and no shared database was touched.

- Backend `make test-integration` (`-race`, real PostgreSQL 18.7, disposable
  user-space cluster) passed, plus `vet` and `fmt-check`.
- CLI `make check` and shared `go test -race`/`vet`/`gofmt -l` passed.
- An independent live probe ran against the real `mindmesh-api` (`ba414bd`),
  migrated with `mindmesh-api migrate`, under the restricted `mindmesh_api` role.
  It covered HTTP, MCP and direct pgx checks: **69/69 passed**.
- An independent end-to-end run of the real `mindmesh` CLI binary against
  that API covered connect, list, rotate-unknown, the stdio bridge `whoami`
  through the Go SDK, revoke, and refusal of insecure servers: **19/19 passed**.
- Every token, session token and password the probes created was grepped in
  the API log: **0 occurrences**, and no `mma_` string appears.

The original scratch probes have now been ported into maintained, opt-in
`tests/integration/agents*_test.go` and `cli_test.go`. See
[agent-acceptance.md](agent-acceptance.md) for gates, environment and coverage.
The former 69/19 counts describe the original scratch run, not today's number
of Go test functions/assertions.

### Verified behaviour (live)

- Tokens are `mma_` plus 43 characters, 47 in total, with a 90-day expiry.
  Scopes are returned sorted, owner and tenant come only from the session, and
  `lastUsedAt` starts as `null` and is set after the agent uses `/mcp`.
- Session tokens on `/mcp` get `401` with `WWW-Authenticate: Bearer`. Agent
  tokens on `/v1/auth/session`, `/v1/agents` and `/v1/fast-track/requests` get `401`.
- These IDs all return byte-identical `404 NOT_FOUND` for both rotate and delete:
  another owner in the same tenant, another tenant, unknown, uppercase,
  malformed, and a foreign agent. Unauthenticated rotate or delete of a real ID
  returns `401`, not `404`.
- Validation rejects duplicate, unknown, empty or null scopes, control-character
  or blank names, `ownerId`/`tenantId` body fields, query overrides, and bodies
  on DELETE.
- Rotation: the old token gets `401` immediately and the new one works.
  Expired agents get `401`. Revocation returns `204` and the next `/mcp` call
  gets `401`. Deleting the owner cascades, so that agent also gets `401`.
- `/mcp`: `GET` and `DELETE` return `405`, bodies over 1 MiB return `413`, and
  cross-site browser `Origin` returns `403`. `no-store` is set. The per-agent
  limit trips at request 121 with `Retry-After`, and other agents are
  unaffected. `whoami` returns only the caller's agent, owner and tenant.
- Agent limit race: 26 concurrent creates gave exactly 20 × `201` and 6 × `409`,
  and the database holds exactly 20 agents.
- Database, using the runtime role:
  - It gets `42501` for `SELECT token_hash`, for `WHERE token_hash=`, for
    `SET token_hash=token_hash`, and for `RETURNING token_hash`.
  - With no tenant context it sees 0 rows, and foreign tenants are invisible
    and cannot be deleted.
  - `WITH CHECK` rejects a foreign-tenant insert (`42501`), and the composite
    foreign key rejects a cross-tenant owner (`23503`).
  - `app.agents` has RLS enabled and forced, and neither the runtime role nor
    `mindmesh_agent` owns it.
- `auth.resolve_agent_token(bytea)`:
  - It is `SECURITY DEFINER`, owned by `mindmesh_agent`, which is `NOLOGIN`,
    non-superuser, `NOBYPASSRLS`, without `CREATEROLE`/`CREATEDB`, and not
    assumable by the runtime.
  - `search_path=pg_catalog, pg_temp`. There is no `PUBLIC` EXECUTE, and the
    runtime has EXECUTE.
  - Unknown, NULL and expired digests return 0 rows, so expiry is checked inside
    the function. A CONNECT-only unrelated role gets `42501`.
- CLI:
  - Directories are `0700`, files `0600`, the token file has no trailing
    newline, and the metadata has exactly the 6 contract fields with no token.
  - The token and password never appear on stdout or stderr.
  - The server-side session count is unchanged after connect, list, a
    wrong-password attempt and a failed rotate, so every path signs out.
  - Revoke deletes the local files. `http://example.com` is refused before any
    password is sent.

## Findings

### QA-AG-001: Low: `/mcp` does authentication database work before throttling

- `services/api/internal/httpapi/mcp.go:22-33` and
  `services/api/internal/usecase/agent_access.go:35-51`.
- On every request, `AuthenticateAgent` runs `resolve_agent_token` and then a
  `TouchAgent` write transaction (`SET` tenant plus a conditional `UPDATE`),
  and only then checks the per-agent limit. An agent over its limit still costs
  two database round trips per request.
- Well-formed but unknown `mma_` tokens hit the database with no per-peer limit.
  Malformed tokens are rejected in Go.
- To reproduce: send 200 `/mcp` requests with one valid token. Requests 121 and
  later get `429`, but each still executed the resolve query and the
  touch transaction. You can confirm this with `pg_stat_statements` or
  statement logging.
- Suggestion: check the per-agent limiter right after resolution and before
  `TouchAgent`. Consider a per-peer limiter for `401` outcomes.
- Related: the limiter's `maxClients` overflow bucket (`ratelimit.go:43`) makes
  more than 10,000 agents in one minute share a single bucket. This is a
  process-local design limit.

### QA-AG-002: Low: `POST /v1/agents` parses the body before authenticating

- `services/api/internal/httpapi/agents.go:26-31` (`decode` runs before the
  session check in the use case).
- To reproduce: `POST /v1/agents` with no `Authorization` header and body `{`
  returns `400 VALIDATION_ERROR` instead of `401`. A well-formed body without a
  token correctly returns `401`.
- No data leaks, but auth precedence is inconsistent with rotate and delete,
  which return `401` before `404`. Suggestion: resolve the session first.

### QA-AG-003: Info: owner isolation is enforced in SQL, not by policy

- The `agents_isolation` policy enforces only the tenant. Owner filtering is
  the `owner_id = $2` clause in `postgres/agents.go` and `agent_access.go`, as
  the contract specifies.
- The runtime has `UPDATE(token_hash)`. A future query that omits the owner
  clause could therefore replace a same-tenant colleague's digest, which is a
  credential takeover.
- This is mitigated by backend store tests (`postgres/agents_test.go`) and the
  live checks above. A possible defense-in-depth step is an `app.user_id` GUC
  in the policy.

### QA-AG-004: Info: the token digest unique constraint is an existence oracle

The runtime may insert `token_hash` and gets `23505` if a digest exists. This
needs a known digest and gives no bulk read. It is acceptable inside the
stated trust boundary.

### QA-AG-005: Info, fixed: credentials directory symlinks

Coordinator fix `e62aa72` independently rechecked by source review and running
the shared-module race tests. Root/workspace symlinks are rejected before chmod
or write; Unix ownership is checked against the current UID. The negative
symlink tests and ordinary private-folder lifecycle tests pass. Foreign-UID
filesystem simulation was not performed (the reviewer has no chown privilege);
that branch was reviewed read-only. Non-Unix ownership handling is explicitly
documented by the implementation as relying on permission/symlink checks.

Original finding:

- `packages/go/credentials/credentials.go:93-100`.
- `Save` follows a symlinked `<root>/<slug>` directory, applies `chmod 0700`
  to the target, and writes there. A scratch test confirmed this.
- Exploiting it needs write access to the user's `0700` credentials root.
  `chmod` fails on directories owned by another user, and `readPrivate` rejects
  files that others can read, so a planted directory cannot receive or supply
  usable credentials.
- Suggestion: `Lstat` the directories and check the owner UID.

### QA-AG-006: Info, fixed: unsafe server-controlled terminal text

Coordinator fix `40e6ae3` independently rechecked by source review and CLI race
tests, including `TestServerTextIsSanitized`. Error fields/messages, displayed
names and scopes now strip control and bidi override/isolate characters.

Original finding:

- `apps/cli/internal/cli/agent.go:100-101` prints `Detail.Message`, and the
  `list` output prints agent names.
- A malicious server could inject terminal escape sequences. The server we
  ship validates names. Suggestion: strip control characters before printing.

### QA-AG-007: Info, fixed: malformed tool schemas

Coordinator fix `05bd53e` independently rechecked by source review and CLI race
tests, including `TestBridgeSkipsMalformedServerTools`. Invalid schemas are
rejected, SDK registration panics are contained, and valid tools still register.
A temporary external hostile-server probe returned `tools:[null]` to the real
CLI: it exited normally without a panic. Although the warning path reads
`tool.Name`, the pinned SDK filters nil entries before that loop; the suspected
nil-dereference regression was **not reproduced** and is not an open finding.

Original finding:

- `apps/cli/internal/cli/bridge.go:79-86` re-registers tools from the
  server's list.
- The SDK's `AddTool` panics on a non-object input schema, so a hostile server
  can crash the local bridge. Nothing is disclosed.

### PROC-001: approved by coordinator, not a blocker

- `feat/cli-agents` commit `b06abcd` rewrites the frozen "CLI bridge" section.
  It changes from forwarding every JSON-RPC message unchanged to an SDK
  client/server that re-exposes tools only, with the list fixed at startup.
  The same branch adds `./apps/cli` to root `go.work`.
- The implementation follows the amended text, not the frozen text on
  `feat/agent-contract`. The coordinator explicitly approved this amendment as
  contract owner and confirmed root workspace ownership. SDK session negotiation
  is required for correct per-request MCP headers; raw forwarding could not
  provide them.

## Persisted-suite integration verification

Built read-only exported source from `integration/local` snapshot **`b60ac04`**
(which includes the three CLI fixes and backend hardening) into a private
`/tmp/opencode/qa-agents-*` directory. This does not alter or poll other agents'
worktrees. Host Go 1.27.2 and user-space PostgreSQL 18.7; no Docker or native GUI.

Created a fresh isolated cluster bound only to loopback TCP, with independently
allocated ephemeral database/API ports (not demo ports 55440/8080). Migrated
with the real API binary; supplied real restricted runtime, fixture-admin and
CONNECT-only unrelated login URLs. Registration enabled; normal registration
and login limits set to 1000/minute. No automatic schema/cluster setup was added
to ordinary test targets.

Actual commands/results:

- QA module `make test`, `make vet`, `make race`: passed. These compile all
  suites but execute only local diagnostics. Foundation-client diagnostic
  findings are historical; the separate `b393a46` verification remains valid.
- Six negative Make preflight cases: missing isolation/API/unrelated-role
  configuration or missing/relative/non-executable CLI path all failed before
  tests, without echoing the supplied credential sentinel.
- `make live-agents`: all seven scenario subtests passed under `-race`.
- `MINDMESH_CLI_BINARY=<absolute integration-built CLI> make live-cli`:
  real CLI lifecycle and real stdio bridge passed under `-race`.
- `make acceptance`: auth HTTP 4/4, auth PostgreSQL 3/3, then the persisted
  agent suite all passed, with no skips. `make live-cli` passed again separately.
- Exported integration CLI `go test -race -count=1 ./...` and `go vet ./...`:
  passed. Shared-module equivalents: passed. After stopping the test API,
  backend `make test-integration vet fmt-check` passed against this private
  cluster, including real PostgreSQL and race checks.
- Captured API log: zero fixture passwords/database fixture secrets or `mma_`
  strings. This scan does not claim exhaustive session-token log instrumentation.

One initial live-target attempt failed transport because the tool's background
API lifetime had elapsed. Explicitly relaunched the same test API with an
adequate lifetime; the subsequent standalone and aggregate runs above passed.
No application fix or relaxed assertion was needed.

The test API and the private PostgreSQL cluster were stopped afterwards;
temporary database-password env file removed. No demo services were touched.

## Not covered

- Docker image/Compose for the agent slice, and the desktop UI for agents.
- Native or desktop-bridge behaviour.
- Statistical timing analysis.
- Default-limit `/v1/auth` rate probes.
- Full `2025-11-25` tool-call compatibility: the persisted raw transport/limiter
  tests now exercise that version's tools/list; SDK whoami negotiates the current
  protocol. This is not a full protocol compatibility certification.
- A full review of SDK internals.
