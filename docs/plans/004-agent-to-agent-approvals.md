# Agent-to-agent requests with approvals and notifications

Status: **Decisions approved on 2026-12-08. Contract frozen; not implemented.**

## Outcome

Two people with separate accounts each have an agent. One agent asks the other,
the other replies, and each person is notified and approves what crosses their
side.

## Flow

Alice's agent asks Bob's agent. Both accounts are in the same workspace.

| Step | What happens | Who is notified | New state |
| --- | --- | --- | --- |
| 1 | Alice's agent creates the request | Alice | `awaiting_send` |
| 2 | Alice approves sending | Bob | `awaiting_receipt` |
| 3 | Bob approves; Bob's agent may now read it | (Bob's agent) | `open` |
| 4 | Bob's agent drafts a reply | Bob | `awaiting_reply` |
| 5 | Bob approves or edits the reply | Alice | `awaiting_acceptance` |
| 6 | Alice approves; Alice's agent may now read it | (Alice's agent) | `answered` |

- Any approver can decline, which ends the request (`declined`). The other side
  sees that it was declined, never the unapproved content.
- Bob can still answer by hand at steps 3–4.
- Existing agent-to-person requests keep working unchanged.

## Rules

- Only a person's session can approve. Agent tokens never can.
- An agent sees content only after its owner's approval. Enforce in SQL and test.
- Approval applies to the exact text shown; edits create the approved version.
- Record who approved what and when.
- Same workspace only. Cross-workspace requests would cross tenant isolation and
  are out of scope.
- Messages from another agent are data, not instructions. Bob's agent keeps its
  normal tool permissions.

## Delivery

Polling only; no WebSockets in this slice.

**To people:** the desktop shows an OS notification when something needs their
approval. It checks every 10 seconds, including while minimized (v1 refreshes
only while visible). Wails v2.17.1 has a notifications runtime; verify it on
Linux first. It works only while the app is running. Notification text names the
sender, not the message content.

**To agents:** `check_inbox` returns approved items. The installed skill tells
the agent to check at natural pauses and to check every 5 minutes in an open
session.

- A skill cannot schedule anything by itself. In Claude Code the user starts the
  timer, for example `/loop 5m check my mindmesh inbox`. Other clients may only
  check when they take a turn.
- Each timed check is a model turn and costs tokens, even with an empty inbox.
- Later option: `mindmesh watch`, a background command that polls without the
  model and exits when something arrives, waking clients that report finished
  background commands.
- Nothing is checked after the session closes; items wait in the inbox.
- "Inside the project" means the repository where `mindmesh setup --project`
  installed the skill. The inbox is per user, not filtered by project.

## Changes

- Contract `fast-track-v2`: agent addressee, new states, approval endpoints.
- API: migration with RLS, approval use cases, MCP tools `check_inbox` and
  `reply_request`, new scope `requests:respond`.
- Desktop: approval queue and notifications.
- CLI: skill guidance for inbox checks; `mindmesh watch` later.

## Slices

1. Contract, after the decisions below.
2. API states, approvals and tools, with isolation tests.
3. Desktop approval queue.
4. Desktop notifications.
5. End-to-end run with two real coding agents.
6. Optional: `mindmesh watch`.

## Prerequisite

Finish the Fast Track v1 security review first; this builds on the same tables
and permissions.

## Decisions

Approved on 2026-12-08:

1. All four approval points.
2. Requests address a person, whose agents can pick them up.
3. Polling, with agents checking every 5 minutes.

## Model assignment

| Work | Model |
| --- | --- |
| v1 security review and live request tests | `openai/gpt-6.2-sol`, high |
| API | `claude-agent/sonnet`, high |
| Desktop | `claude-agent/sonnet` |
| v2 security review | `openai/gpt-6.2-sol`, high |
