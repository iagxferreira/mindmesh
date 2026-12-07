## Outcome
People see requests from agents and answer, decline or defer them.

## Scope
- Included: tabs, detail, answer, decline with reason, defer (1 hour, 1 day,
  1 week) and resume, 10s refresh while visible, REQUEST_NOT_OPEN handling that
  keeps typed text, view-only requests addressed to someone else.
- Excluded: evidence, delegation, knowledge publishing, notifications, threads.

## Dependencies
Base `feat/desktop-members`.

## Verification
`make test` (race, vet), `make check`, `make build`, Playwright against contract
fakes. Screenshots reviewed. Not run against a real Fast Track backend; no
native click-through.

## Risks
- The shared client rejects responses over 1 MiB. A full inbox within the
  contract's limits can exceed that, which would also block sign-in. Needs a
  coordinator decision.
- Drafts live in memory only and are lost on sign-out, expiry or restart.
- Request text is untrusted and rendered only as React text.
