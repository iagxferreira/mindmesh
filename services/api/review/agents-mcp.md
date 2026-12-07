# PR: agent credentials and authenticated MCP endpoint

Not published: no remote. Branch `feat/api-agents-mcp`, base
`fix/api-json-route-errors` (a0d3adb) plus a merge of `feat/agent-contract`.

## Outcome

Users manage agent credentials; an agent connects to `/mcp` and calls `whoami`.

## Scope

- Included: migration `0002`, `auth.resolve_agent_token`, `/v1/agents`, `/mcp`.
- Excluded: projects, scope enforcement, other tools, CLI, shared module.

Commits, reviewable separately: storage and RLS (2936748); use cases and HTTP
(0133dfb); MCP endpoint (56b217a).

## Dependencies

The stacked auth-v1 API branches and the agent contract foundation. Adds
`github.com/modelcontextprotocol/go-sdk` v1.9.0.

## Verification

- `make test-integration` (race detector, real PostgreSQL 18.7): pass.
- RLS and grants under `mindmesh_api`; digests unreadable by the runtime;
  function grants and owner confinement; owner isolation between two users of one
  tenant; agent limit under concurrency.
- SDK client round trip (2026-07-28), legacy 2025-11-25 requests, and a real
  server + PostgreSQL flow with the shared client.
- Host smoke: upgrade of a populated auth-v1 database, no secrets in API or
  PostgreSQL logs.
- Blocked: Docker is unavailable, so no image or Compose run.

## Decisions to confirm

- The 20-agent limit counts every unrevoked agent, including expired ones.
- Session resolution and the agent operation are separate transactions; both are
  tenant scoped.
- Cross-origin `/mcp` requests get 403 `VALIDATION_ERROR` (not in the contract).

## Risks

Plain-text bodies for protocol-level SDK errors on authenticated `/mcp` requests;
unauthenticated attempts are not rate limited; process-local limits.
