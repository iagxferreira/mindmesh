# Agents and MCP connection v1

Status: **Frozen by coordinator on 2026-12-07 for the connection-first slice.**
Changes require coordinator review and a focused contract commit.

Builds on `auth-v1.md`; its transport conventions (strict JSON, 16 KiB bodies,
error envelope, `Cache-Control: no-store`, no query parameters, UUID and RFC3339
formats) apply to every `/v1/agents` endpoint unless stated otherwise.

## Scope

- Users create, list, rotate and revoke **agents** with their desktop/CLI
  session token. Each agent has one active credential.
- Agents call `POST /mcp` with their agent token. The only tool is `whoami`.
- Agents are scoped to **tenant + owner**. Projects are added by a later slice.

## Agent tokens

- Format: `mma_` followed by the unpadded base64url encoding of 32 random bytes
  (47 characters). The prefix lets secret scanners recognise leaked tokens.
- Stored only as a SHA-256 digest. Raw tokens appear only in the `201`/`200`
  bodies of create and rotate.
- Fixed lifetime: **90 days** from issue. Rotation issues a new token with a new
  90-day expiry and invalidates the previous token in the same transaction.
- Agent tokens are rejected (`401 UNAUTHENTICATED`) by every `/v1` endpoint.
  Session tokens are rejected (`401`) by `/mcp`.

## Scopes

`knowledge:read`, `knowledge:propose`, `requests:create`, `requests:read`.

Recorded now, enforced by the tools that need them in later slices. `whoami`
requires only a valid agent credential. Requests must list 1–4 unique, known
scopes; anything else is `400 VALIDATION_ERROR` with `fields.scopes`.

## Types

`Agent`:

```json
{
  "id": "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1",
  "tenantId": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
  "ownerId": "7359953b-97d8-41fd-a0c6-9b02f9b47229",
  "name": "Iago's coding agent",
  "scopes": ["knowledge:read", "requests:create", "requests:read"],
  "createdAt": "2026-12-07T12:00:00Z",
  "expiresAt": "2027-03-07T12:00:00Z",
  "lastUsedAt": null
}
```

- `name`: trimmed, 1–100 Unicode code points, no control characters.
- `scopes`: sorted ascending in responses.
- `lastUsedAt`: RFC3339 or `null`. Updated on successful `/mcp` authentication,
  at most once per minute per agent.
- Revoked agents are deleted from listings; there is no `status` field.

`AgentCredential` (create/rotate response) is exactly `{ "agent": Agent, "token": "mma_…" }`.

## Endpoints (session bearer token required)

| Method | Path | Request | Success |
| --- | --- | --- | --- |
| POST | `/v1/agents` | `{"name": "...", "scopes": ["..."]}` | `201 AgentCredential` |
| GET | `/v1/agents` | none | `200 {"items": [Agent]}` |
| POST | `/v1/agents/{id}/credential` | none (empty body) | `200 AgentCredential` |
| DELETE | `/v1/agents/{id}` | none | `204`, empty body |

- Users see and manage **only their own** agents. An unknown, revoked, foreign
  (other owner or other tenant) or malformed `{id}` returns `404 NOT_FOUND`;
  existence is never revealed.
- At most **20 active agents per user**; the 21st create returns
  `409 AGENT_LIMIT_REACHED`.
- Listing returns all of the caller's agents, newest first; no pagination.
- Deleting revokes immediately: the next `/mcp` request with that token is `401`.
- Owner and tenant come only from the session; the request body carries neither.

New error codes: `NOT_FOUND` (404), `AGENT_LIMIT_REACHED` (409). `NOT_FOUND`
and `METHOD_NOT_ALLOWED` also cover unknown routes, as already implemented.

## MCP endpoint

- `POST /mcp`, Streamable HTTP in **stateless** mode with JSON responses
  (`application/json`), MCP protocol **2026-07-28**; the server also accepts
  **2025-11-25** for client compatibility. Implemented with
  `github.com/modelcontextprotocol/go-sdk` v1.9.0. `GET`/`DELETE` return `405`.
- Every request needs `Authorization: Bearer mma_…`. Missing, malformed, unknown,
  expired or revoked tokens, and session tokens, get `401` with
  `WWW-Authenticate: Bearer` and the standard JSON error envelope. No OAuth
  metadata is advertised (`resource_metadata` is omitted).
- The credential is resolved on **every** request, so revocation is immediate.
  The owner must still exist in the same tenant.
- Request body limit: 1 MiB (`413`). Per-agent rate limit: 120 requests per
  minute (`429 RATE_LIMITED`, `Retry-After`).
- Tool handlers run with transaction-local tenant context derived from the
  credential, under the restricted runtime role and RLS. MCP is a transport
  adapter: tools call use cases, not SQL.
- Logs record agent ID, tool name and outcome; never tokens, arguments or results.

### Tool `whoami`

- Input: empty object. Annotations: `readOnlyHint: true`, `idempotentHint: true`.
- Structured output (also serialised as the text content):

```json
{
  "agent": { "id": "…", "name": "Iago's coding agent", "scopes": ["…"], "expiresAt": "…" },
  "owner": { "id": "…", "name": "Iago Lima", "email": "iago@acme.example" },
  "tenant": { "id": "…", "name": "Acme Engineering", "slug": "acme" }
}
```

## Database requirements

- Agents live in a tenant-owned table with forced RLS (`USING` + `WITH CHECK`),
  a composite reference `(tenant_id, owner_id)` to users, and a unique token
  digest. Runtime grants are minimal; the runtime can never read token digests
  in bulk.
- Create/list/rotate/delete run in the caller's session transaction with the
  normal tenant context; owner filtering is enforced in SQL (`owner_id = $user`)
  and tested, not left to handlers.
- Token resolution happens before tenant context exists, so it uses one narrow
  `SECURITY DEFINER` function, for example
  `auth.resolve_agent_token(bytea) -> table(tenant_id, agent_id, owner_id, scopes, expires_at)`,
  owned by a dedicated `NOLOGIN`, non-owner, `NOBYPASSRLS` role, with pinned
  `search_path`, `PUBLIC` execute revoked, and expiry checked inside the function.
  Same hardening and grant tests as the auth-v1 bootstrap functions.

## CLI credentials folder

Written and read by the CLI through the shared `packages/go/credentials` package:

```text
$XDG_CONFIG_HOME/mindmesh/credentials/<tenant-slug>/<agent-id>.token   token only
$XDG_CONFIG_HOME/mindmesh/credentials/<tenant-slug>/<agent-id>.json    metadata
```

- Default `$XDG_CONFIG_HOME` is `~/.config`. Directories `0700`, files `0600`,
  written atomically. Path components are validated (slug pattern, UUID) so a
  server response can't cause path traversal.
- Metadata: `{ "server", "tenantSlug", "agentId", "name", "scopes", "expiresAt" }`.
  The token file contains only the token, with no trailing newline.

## CLI bridge

`mindmesh mcp --agent <agent-id>` is a stdio MCP server. It connects to
`<server>/mcp` as an MCP client with the bearer header, lists the server's tools
at startup, re-exposes them over stdio and forwards each tool call with its raw
arguments and result unchanged. Both sides use the Go SDK, so each speaks a
correctly negotiated protocol version (a byte-level proxy cannot set the
per-request protocol headers for clients that negotiate with `initialize`).
Connection guidance extension, approved by the coordinator on 2026-12-07:
the bridge preserves server `instructions` and, when advertised, re-exposes
the remote prompt catalog and forwards prompt arguments/results. Tool-call
metadata and input-response fields are preserved for transport correlation;
none is accepted as authentication or authorization.
Resources and server-initiated subscriptions remain deferred.
stdout carries only protocol messages;
diagnostics go to stderr without secrets. Redirects are refused, so the token
is never sent to another origin.
