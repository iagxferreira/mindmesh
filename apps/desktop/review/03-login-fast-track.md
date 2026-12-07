## Outcome
A user can sign in to a workspace, reach a protected empty Fast Track inbox, and
sign out. The token stays in Go memory; React receives safe metadata only.

## Scope
- Included: login, session revalidation (focus, every minute, fixed expiry),
  logout with a warning when revocation is unconfirmed, empty inbox, server
  change clearing auth, plain-language password rule, error alert focus, desktop
  Makefile with the WebKitGTK 4.1 tag.
- Excluded: Fast Track requests and replies, persistent login, other features.

## Dependencies
Base `feat/desktop-registration` at `c33cd27`, itself on `feat/desktop-shell`
(`f315a6e`). Commits, in order:
1. `style(desktop)`: Prettier formatting of earlier slices only.
2. `build(desktop)`: Playwright 1.65.2 and `PLAYWRIGHT_PORT`.
3. `feat(desktop)`: login, logout, Fast Track, tests and baselines.
4. `fix(desktop)`: password wording and registration `minlength`.
5. `build(desktop)`: Makefile, README, ignore Wails checksum file.
6. `fix(desktop)`: alert focus after render.

The stricter shared client (`b393a46`) is not in this branch; recheck the bridge
after integration.

## Verification
Ubuntu 24.04, Go 1.27.2, Node 26.12.0, via `mise exec --`.
- `npx tsc --noEmit`: pass.
- `make test` (`go test -race`, `go vet`): pass.
- `make check`: pass; test adapter absent from production, no token in bindings.
- `npm run test:e2e`: 29 passed; `--repeat-each=5`: 145 passed.
- `make build`: native `build/bin/mindmesh`, linked to WebKitGTK 4.1.
- `MINDMESH_DESKTOP_TEST_URL=http://127.0.0.1:8080 go test -race -count=1 -v
  -tags webkit2_41 -run Live ./...`: pass against the live API (backend
  `a0d3adb`): register, logout, revoked token rejected, login, inbox, logout.
- Screenshots: 1440×960 baselines reviewed, see
  `frontend/e2e/visual-review.md`.

## Not verified / history
- The native smoke checklist in the README has not been performed or recorded.
- Registration visual baselines first appear in commit 3. On `c33cd27` through
  commit 2, the screenshot assertions fail for lack of a baseline.
- One run at commit 4 failed an alert-focus assertion. It did not reproduce in
  120 targeted runs; commit 6 removes the unsafe frame-callback ordering.

## Risks
Session state is lost on restart by design. An unsupported (non-empty) inbox
response leaves the last verified empty view with an error. No remote is
configured: this is a local review unit, not a hosted PR.
