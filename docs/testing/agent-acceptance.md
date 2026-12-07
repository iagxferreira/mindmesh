# Independent agent/MCP and CLI acceptance

This persists the former scratch probes from `review-agents-mcp.md`: 69 agent
checks and 19 CLI checks, reorganized into maintained suites with stronger
fixture-error handling and result assertions. Those original counts are not
the current test count: `TestLiveAgents` now has seven named scenario subtests,
and `TestLiveCLI` includes a real stdio bridge subtest. No check is replaced by
an unconditional diagnostic PASS.

## Safety and prerequisites

Read [the auth acceptance instructions](auth-acceptance.md) first. Supply the same
isolated API/database and role configuration:

```text
MINDMESH_ACCEPTANCE=isolated
MINDMESH_DB_FIXTURES=allow
MINDMESH_API_URL=<isolated HTTPS origin or loopback HTTP origin>
MINDMESH_RUNTIME_DATABASE_URL=<actual restricted API login>
MINDMESH_ADMIN_DATABASE_URL=<fixture-only admin, never the API runtime>
MINDMESH_UNRELATED_DATABASE_URL=<CONNECT-only unrelated login>
```

The database must be migrated through the agent migration. Registration must be
enabled and normal auth limits raised for acceptance (1000/minute was tested).
Agent/MCP credentials retain the real per-agent limit of 120/minute. Run against
a fresh or otherwise controlled limiter window: the suite verifies 120 successful
requests followed by `429`, so a window rollover in the middle of that short
probe must be distinguished from a defect.

No target starts a server, installs a tool, migrates a database, creates/destroys
a cluster, or performs global resets. The only persistent mutations are
uniquely named fixture tenants/users/agents/sessions. `live-agents` creates a
colleague in its own new tenant, then deletes **only that fixture user** to
check cascade revocation; expiry updates and transactional RLS write probes are
likewise scoped to this run's fixture records. There is no DROP/TRUNCATE,
volume cleanup, global role modification, or production data access.

Missing environment or executable prerequisites cause Make to fail before any
Go tests. If prerequisites are present but the API/database is unavailable,
tests fail, not skip. Direct Go invocation skips by default when isolated mode
is absent; in isolated mode it hard-fails on missing fixture prerequisites.

## Commands (from `tests/integration`)

```sh
make test                 # compile all suites; local diagnostics only
make vet
make race                 # local diagnostics only, under race detector
make live-agents          # real API + MCP + restricted-role SQL, under -race
make acceptance           # auth HTTP + auth PG + live-agents, serialized

# Build the real CLI explicitly outside the acceptance target, then:
export MINDMESH_CLI_BINARY=/absolute/path/to/mindmesh
make live-cli             # real CLI executable and API, under -race
```

The CLI path must be an existing absolute executable file; no implicit build or
installation occurs. The harness overrides `XDG_CONFIG_HOME` with `t.TempDir()`
and replaces account defaults for the fixture tenant. It never reads or writes
the user's real credentials directory. CLI commands receive passwords on stdin,
not argv. Child commands and stdio sessions have bounded contexts; closing the
SDK session reaps the child before stderr is inspected.

`acceptance` intentionally excludes CLI because the binary is an additional
prerequisite. It includes agents because those use the existing API/PG role
requirements. Do not call `make test` or `make race` live acceptance.

## Persisted evidence matrix

Agent suite:

- Token shape, fixed 90-day TTL, sorted scopes, owner/tenant identity and
  initial/recorded `lastUsedAt`.
- Session tokens rejected on MCP, agent tokens rejected on session/list/inbox/
  create endpoints, MCP `401` challenge.
- Same-tenant colleague, cross-tenant, unknown, uppercase and malformed ID
  rotate/revoke return identical `404`; unauthenticated requests return `401`.
  Lists exclude other owners.
- Invalid scopes/names, owner/tenant body overrides, query overrides and bodies
  on empty-body operations are rejected.
- Rotation, immediate revocation, expiry checked by HTTP **and SQL resolver**,
  and cascade revocation on fixture-owner deletion.
- Real SDK `tools/list` and `whoami` with annotations, correct safe identity,
  matching text and structured results, no bearer token. SDK negotiates the
  current protocol; raw rejection/limiter requests use supported `2025-11-25`.
- MCP method/body/origin checks, no-store, per-agent 120/minute limit with
  positive `Retry-After`, another agent unaffected.
- 26 simultaneous creates yield exactly 20 creations and 6 cap conflicts;
  inspect database cardinality independently.
- Actual restricted runtime cannot SELECT/filter/RETURNING/read-in-UPDATE
  token hashes. Forced RLS, positive own-row write control, absent/foreign/
  pooled-context visibility, foreign DELETE/INSERT denial, composite owner FK.
- Hardened resolver owner, non-owner/NOLOGIN/NOBYPASSRLS attributes, no runtime
  membership, pinned path, no PUBLIC execution, runtime execution, invalid and
  live digest controls, actual unrelated-role denials.

CLI suite:

- Connect/list/failing-rotate/revoke leave the server session count unchanged;
  wrong-password invocation adds none.
- Exact private directory/file modes, regular files, no token newline, safe
  metadata, no credentials printed.
- Actual SDK stdio client -> real CLI child -> remote MCP -> correct whoami,
  with text/structured consistency.
- Revocation deletes both files and makes the old token fail immediately.
- Non-loopback HTTP is refused before credentials can be sent.

The independent HTTP code uses private fixture views solely to assert wire
responses. These are not an application client, duplicate production bindings
or persistence entities; they let QA remain buildable on its auth foundation.

## Limitations

No browser/desktop/native IPC is exercised. Docker, outage behavior, complete
SQL privilege matrices, full failed-auth load instrumentation and timing analysis
remain separate checks. Log review is external to these suites: without an
operator-supplied captured API log, tests cannot attest deployment logging.
The protocol suites suppress raw response/error bodies and secrets on failure.
See `review-agents-mcp.md` for actual run revisions and review dispositions.
