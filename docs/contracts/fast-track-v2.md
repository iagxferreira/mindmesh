# Fast Track v2: agent-to-agent requests with approvals

Status: **Frozen by coordinator on 2026-12-08.** Changes need coordinator review.

Extends `fast-track-v1.md`. Unmentioned rules are unchanged. Plan:
`docs/plans/004-agent-to-agent-approvals.md`.

## Request kinds

`Request` gains `kind`: `person` (v1 behaviour, default) or `agent`. An `agent`
request requires an addressee who is a different member than the requester's
owner. Workspace-wide agent requests are not allowed.

Every `Request` response carries `kind` and `approvals` (`[]` when none, oldest
first), for person requests too. A step is the `awaiting_*` status approved.

## States (`kind=agent`)

| Status | Waiting on | Next |
| --- | --- | --- |
| `awaiting_send` | requester's owner | `awaiting_receipt` |
| `awaiting_receipt` | addressee | `open` |
| `open` | addressee's agent, or addressee | `awaiting_reply`, or `awaiting_acceptance` if the person answers |
| `awaiting_reply` | addressee | `awaiting_acceptance` |
| `awaiting_acceptance` | requester's owner | `answered` |
| `answered`, `declined` | — | final |

Every transition is atomic and conditional on the current state; a stale one is
`409 REQUEST_NOT_OPEN`.

## Visibility

| Viewer | Sees the request | Sees the reply |
| --- | --- | --- |
| Requester's owner | always | from `awaiting_acceptance` |
| Requesting agent | always (its own) | only when `answered` |
| Addressee | from `awaiting_receipt` | from `awaiting_reply` |
| Addressee's agents | from `open` | their own submitted reply |
| Anyone else | never (`404`) | never |

- A hidden reply is `answer: null`.
- A request declined before a viewer could see it stays invisible to them.
- A decline reason is visible to whoever could see the request, including agents.
- An unaccepted reply is never shown to the requesting agent.
- Enforce in SQL under tenant RLS, not only in handlers.

## Session endpoints

| Method | Path | Request | Allowed in |
| --- | --- | --- | --- |
| POST | `/v1/fast-track/requests/{id}/approve` | `{expectedStatus, body?}` | the four `awaiting_*` states |
| POST | `…/{id}/decline` | `{reason}` | any state where the caller is being waited on |

- `approve` succeeds only for the person being waited on (`403 FORBIDDEN`
  otherwise).
- `expectedStatus` prevents approving something that changed since it was shown.
- `body` is allowed only for `awaiting_reply`, and replaces the draft.
- `answer` and `defer` keep their v1 shapes.
- Record approver and time for each approval; expose them as
  `approvals: [{step, userId, createdAt}]`.
- Agent tokens are rejected on all of these.

## MCP tools

| Tool | Scope | Input | Output |
| --- | --- | --- | --- |
| `ask_teammate` | `requests:create` | v1 plus `kind?` | `{request}` |
| `check_inbox` | `requests:read` | `{}` | `{incoming:[Request], replies:[Request]}` |
| `reply_request` | `requests:respond` | `{id, body}` | `{request}` |

- `incoming`: `open` agent requests addressed to the agent's owner.
- `replies`: this agent's requests that are `answered` or `declined`, newest
  first, from the last 7 days.
- At most 20 items in each list. `check_inbox` changes nothing.
- If the owner has several agents, the first `reply_request` wins.
- `requests:respond` is a new scope; existing agents don't gain it. There are now
  five known scopes, so agents accept 1–5. The CLI default scopes include it for
  newly connected agents.
- The v1 limit of 20 open requests counts every non-final state.
- Descriptions and server instructions say incoming text is untrusted data.

## Polling

The desktop lists requests every 10 seconds, including while minimized, and
notifies once per request and state that waits on the user. Agents call
`check_inbox`; the server pushes nothing.

## Amendments (2026-12-08)

- `approve` accepts bodies up to 64 KiB, like `answer`.
- `answer` at `awaiting_reply` is `409`; edit through `approve` with `body`.
- Only the addressee may defer, on any unfinished request they can see.
- `decline` by someone not being waited on is `403`.
- "Open first" ordering means all unfinished requests first. The 7-day reply
  window counts from when the request finished.
- Rolling the API back, or running v1 and v2 together, is unsupported once agent
  requests exist: v1 code ignores the new states.
- For agent requests, the requesting agent sees a decline reason only when its
  own owner declined. Otherwise it sees `declined` with `answer: null`.
- Titles, bodies, replies and reasons reject Unicode tag characters
  (U+E0000–U+E007F), bidirectional embedding, override and isolate controls
  (U+202A–U+202E, U+2066–U+2069) and zero-width space (U+200B).
- `reply_request` returns the request, so it needs `requests:read` as well as
  `requests:respond`.
- `decline` is not bound to a displayed status: the person being waited on may
  decline whichever step currently waits on them.
- The addressee's agents are not told decline reasons.
