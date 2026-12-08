## Outcome
Members can join with an invite code or replace a temporary password; admins list
members, add accounts, and create or revoke invitations.

## Scope
- Included: `member` role, join, forced password change, admin Members screen.
- Excluded: member removal, role changes, email, password reset, request inbox
  (next stacked branch).

## Dependencies
Base `feat/fast-track-contract` (`5b140f6`).

## Verification
`make test` (race, vet), `make check`, Playwright: pass against contract fakes.
Screenshots reviewed (`frontend/e2e/visual-review.md`). Not run against a real
members backend; no native click-through.

## Risks
The invite code is shown in the UI by design, held only in component memory.
Copying places it on the system clipboard, which the app does not clear.
