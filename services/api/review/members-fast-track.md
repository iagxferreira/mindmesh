# PRs: members, then the Fast Track ask/answer loop

Not published: no remote. Contract: `docs/contracts/fast-track-v1.md`.

## 1. feat/api-members (base: feat/fast-track-contract)

- Outcome: admin and member roles, members, invitations, join, password change
  with a forced-change gate; migration `0003`.
- Excluded: removal, role changes, email delivery, password reset.
- Verification: `make test-integration` on PostgreSQL 18.7: single-use race,
  cross-tenant and runtime-privilege checks, gate on every session route.
- Note: two SECURITY DEFINER functions (`session_password`, `change_password`)
  run after authentication so the runtime still cannot read password hashes.

## 2. feat/api-fast-track (base: 1)

- Outcome: request endpoints and MCP tools `list_teammates`, `ask_teammate`,
  `get_request`; migration `0004`.
- Excluded: delegation, knowledge, notifications, threads.
- Verification: visibility and action rules in SQL, cross-tenant, first answer
  wins, open limit, real HTTP + MCP loop.
- Choices to confirm: deferring a closed request is 409; a past `until` is 400;
  `until` must be present (`null` clears).

## Open contract problems

- 100 listed requests can exceed the shared client's 1 MiB response limit.
- The 16 KiB body limit rejects some answers within 8000 code points.

## Risks

A login that verified the old password just before a change can still create a
session after the revocation. Blocked: Docker and Compose checks.
