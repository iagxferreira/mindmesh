## Outcome
People approve, edit or decline agent-to-agent requests, and are notified.

## Scope
- Included: the four approval steps with `expectedStatus`, draft reply editing,
  decline with reason, Waiting tab, 10s background polling, OS notifications.
- Excluded: acting on a notification click, persisting "already notified",
  showing the approval history.

## Dependencies
Shared v2 types and client; the v2 API for any real run.

## Verification
`make test`, `make check`, `make test-ui`, `make test-visual` against contract
fakes. New screenshots await human review (`frontend/e2e/visual-review.md`).
Not run against a v2 backend; no native click-through.

## Risks
- The shared client rejects v1 responses, so this needs a v2 server.
- While the window is visible, the UI and the bridge each list every 10s.
- Person requests open to you (including workspace-wide ones) also notify.
