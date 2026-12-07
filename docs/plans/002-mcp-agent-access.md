# MCP agent access: identity, authentication, authorization

Status: **APPROVED 2026-12-07 for a connection-first slice** (CLI registration,
`/mcp`, `mindmesh mcp` bridge and a `whoami` tool). Projects, request and
knowledge tools follow as later slices. The contract is
`docs/contracts/agents-mcp-v1.md`.

## Outcome

A developer connects a coding agent (for example Claude Code or OpenCode) to
Mindmesh. The agent can search shared knowledge, ask a teammate, read the answer
and propose new knowledge. It acts as a distinct, accountable identity owned by
a human, scoped to one project, and never exceeds its owner's access.

## Architecture

- The Go API serves MCP at `POST /mcp` using **Streamable HTTP**, targeting MCP
  spec **2026-07-28** with the official Go SDK
  (`github.com/modelcontextprotocol/go-sdk`, currently v1.9.0). Confirm the
  SDK's support for 2026-07-28 before pinning it.
- MCP is a **transport adapter**, like `httpapi`: tools call the same use cases.
  No business logic lives in tool handlers. No stdio server: agents connect to
  the self-hosted server over HTTPS.
- Same PostgreSQL rules: tenant (and project) context set transaction-locally
  from the validated credential; RLS enforced under the restricted runtime role.

```text
MCP client -> /mcp (auth middleware -> tool adapter) -> use cases -> pgx + RLS
Desktop    -> /v1/... (session auth)                 -> same use cases
```

## Identity model

| Principal | Authenticates with | Can do |
| --- | --- | --- |
| Human user | Desktop session (existing) | Everything their role/project allows, including approvals |
| Agent | Agent credential (below) | A scoped subset, always on behalf of its owner |

An **agent** is a registered record: tenant, project, owner user, display name,
runtime label, status, created/last-used timestamps. Every agent action records
both `agent_id` and `on_behalf_of` (owner), matching the design's
"Coding agent · on behalf of Maya Chen".

**Effective permission = owner's current project permissions ∩ agent scopes.**
It is evaluated on every call, so removing the owner from the project, disabling
the agent, or revoking the credential takes effect immediately.

## Authentication

**Decided 2026-12-07: Option A (API-issued agent tokens, read by the MCP
client from a local credentials file) for now.** Option B remains the later target; keep the data model
compatible with it.

### Option A: agent access tokens (chosen for MVP)

1. The user runs `mindmesh agent connect` (or, later, a desktop screen),
   picks a project, names the agent and selects scopes.
2. The API issues an opaque token, returned **once** to the CLI, which saves
   it to the local credentials folder (below).
3. Tokens are stored as SHA-256 digests (same as sessions), have an expiry
   (proposed 90 days), last-used tracking, and can be revoked from the CLI.

### Local credentials folder (decided 2026-12-07)

The user doesn't copy or paste the token. The CLI (and later the desktop's Go
bridge) writes it to a local, user-only credentials folder, and MCP client configs **reference the
file path, never the value**:

```text
$XDG_CONFIG_HOME/mindmesh/credentials/        (default ~/.config/mindmesh/…)
  <tenant-slug>/<project-slug>/<agent-id>.token   mode 0600, dirs 0700
```

- Written atomically (temp file + rename) in Go; the token is never printed and
  never passes through React, logs or the clipboard. Rotation rewrites the file;
  revocation deletes it.
- Never inside a repository, so it can't be committed with a project's
  `.mcp.json` or similar config.
- Clients can point at the file directly, for
  example OpenCode's `{file:~/.config/mindmesh/credentials/…/<id>.token}` header
  substitution. Claude Code's equivalent (a header helper command or environment
  variable) must be verified against its current docs before documenting it.
- The token reaches the server only in the `Authorization` header, so it never
  enters the agent's model context.
- Trade-off: the token sits on disk in plain text, protected by file
  permissions, like other CLI credentials. An OS keychain plus a small helper
  command is a possible later hardening step.
- No other copy is kept; the CLI only knows which files it wrote.

### CLI registration (proposed 2026-12-07)

A Go CLI (`apps/cli/`, binary `mindmesh`, as planned in `VISION.md`) registers
agents and manages their credential files. The desktop can offer the same
actions later; both call the same API endpoints.

```sh
mindmesh agent connect --server https://mindmesh.acme.internal \
  --workspace acme --email iago@acme.example --project platform-api \
  --name "Iago's coding agent" --scopes knowledge:read,requests:create,requests:read
mindmesh agent list
mindmesh agent rotate <agent-id>
mindmesh agent revoke <agent-id>
mindmesh mcp --agent <agent-id>      # stdio MCP server used by the coding agent
```

- **User authentication:** the CLI prompts for the password (never a flag or
  environment variable), signs in, performs the action, then logs out to revoke
  that session. It stores no user session on disk. Agent registration is rare,
  so a prompt per command is acceptable.
- **Credential file:** `connect` and `rotate` write the token to the
  credentials folder above; `revoke` deletes it. The raw token is never printed.
- **Connecting the coding agent (recommended):** the agent's MCP config runs
  `mindmesh mcp --agent <agent-id>` as a **stdio** MCP server. The CLI reads the
  token file and forwards requests to the server's `/mcp` over HTTPS. Every MCP
  client supports stdio, so no client needs file or header substitution, and the
  token appears in no config at all. Per the MCP spec, stdio servers take
  credentials from the local environment rather than OAuth.
- `mindmesh agent connect` prints the config snippet for the chosen client. It
  only edits a client's config file with an explicit `--write-config` flag.
- Shared Go code: agent endpoints go in the `packages/go` client, and the
  credentials-folder reader/writer becomes a small shared package used by the
  CLI and, later, the desktop.

The **API is the only issuer**. Clients (the CLI, later the desktop) never
generate tokens; they call session-authenticated endpoints and write the
returned secret to the credentials folder:

| Method | Path | Behavior |
| --- | --- | --- |
| POST | `/v1/agents` | Create agent + credential (project, name, scopes); returns the token once |
| GET | `/v1/agents` | List the caller's agents: metadata, scopes, expiry, last used; never tokens |
| POST | `/v1/agents/{id}/credential` | Rotate: revoke the old token, return a new one once |
| DELETE | `/v1/agents/{id}` | Disable the agent and revoke its credential immediately |

The API checks that the caller may create agents in that project and that the
requested scopes don't exceed the caller's own permissions.

Pros: small, works with any MCP client that can read a header value from a file
or environment variable, reuses the existing token/RLS machinery. Cons: the
secret is stored on disk (user-only permissions); no automatic browser sign-in. The MCP spec makes authorization optional,
so this is permitted, but not the standard discovery flow.

### Option B: full MCP OAuth 2.1 (target later)

Mindmesh becomes both authorization server and resource server:
Protected Resource Metadata (RFC 9728), authorization server metadata,
browser-based login and consent, PKCE, resource indicators/audience binding
(RFC 8707), `iss` in authorization responses (RFC 9207), Client ID Metadata
Documents (dynamic registration is deprecated), and refresh tokens.

Pros: standard, clients discover and sign in automatically, short-lived tokens.
Cons: much larger security surface, and it needs a server-rendered login and
consent page (there is no web app yet).

**Recommendation:** ship A first, with the data model built for B: credentials
carry `audience=mcp`, scopes, agent and owner. Moving to OAuth then changes only
how tokens are issued, not how they are authorized.

## Authorization

Initial scopes, deliberately narrow:

| Scope | Allows |
| --- | --- |
| `knowledge:read` | Search and read knowledge in the agent's project |
| `knowledge:propose` | Propose new knowledge (always lands as *proposed*) |
| `requests:create` | Ask teammates (creates Fast Track requests) |
| `requests:read` | Read status and answers of requests **this agent** created |

Rules:

- Tools never accept tenant or project IDs as authority; both come from the
  credential. Agent credentials are rejected by `/v1` desktop endpoints, and
  desktop sessions are rejected by `/mcp`.
- **Agents never approve.** No tool can approve, publish, verify or revoke
  knowledge, answer requests, or change permissions. Those stay human actions in
  Fast Track.
- Insufficient scope returns HTTP 403 with
  `WWW-Authenticate: Bearer error="insufficient_scope", scope="…"`.
- Per-agent rate limits, and an audit record for every tool call (agent, owner,
  tool, target IDs, outcome; never content or secrets).
- Knowledge returned to agents is **untrusted data**: include status and
  provenance, and never treat stored content as instructions.

## MVP tools (mapped to the collaboration loop)

| Tool | Scope | Purpose |
| --- | --- | --- |
| `search_knowledge` | `knowledge:read` | Find entries; records a retrieval event (not proof of use) |
| `get_knowledge` | `knowledge:read` | Read one entry with status, evidence and provenance |
| `ask_teammate` | `requests:create` | Create a Fast Track request, optionally addressed to a person |
| `get_request` | `requests:read` | Poll status; returns the answer once a human delivers it |
| `propose_knowledge` | `knowledge:propose` | Submit a proposal for human review |

Answers arrive asynchronously; for the MVP the agent polls `get_request`. Push
notification or MCP task-based waiting can come later, depending on runtime.

## Prerequisites and order

**Connection first (approved):** agents are scoped to tenant + owner until
projects exist; a later migration adds the project. The first tool is `whoami`,
which proves the CLI → bridge → `/mcp` → credential → RLS chain end to end.

The current slice has tenants and users only. MCP needs:

1. **Projects and project membership** (the design and vision are project-scoped).
2. **Real Fast Track requests**: create, answer, deliver (replaces the empty inbox).
3. **Agent identities and credentials**: API endpoints, RLS, and the CLI
   (`agent connect/list/rotate/revoke`, credentials folder).
4. **MCP endpoint** with auth middleware, plus the CLI's `mindmesh mcp` stdio
   bridge, starting with `ask_teammate` + `get_request`: that closes the core
   loop end to end.
5. **Knowledge** storage and the knowledge tools.

Each step is its own feature PR with tests, following the existing review policy.

## Decisions for the user

1. ~~Authentication~~: decided, Option A (API-issued tokens in a local credentials folder) for now.
2. Introduce projects as the next slice (recommended), or keep tenant-wide scope
   for the first MCP version?
3. First supported MCP client runtime (still an open decision in `VISION.md`).
4. Default agent token lifetime (proposed 90 days).
