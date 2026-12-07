## Outcome
Pinned Wails/React shell, keyboard-accessible server selection, generated safe
bindings, bundled Geist, and a separately injected browser test adapter.

## Scope
- Included: server health selection, unavailable/missing bridge states, test harness.
- Excluded: registration, authentication, fake inbox content, persistent secrets.

## Dependencies
Base: `feat/desktop-shell` from coordinator foundation; shared Go API/client.
Next slice stacks on this branch.

## Verification
- `mise exec -- npm install`: pass; 0 audit vulnerabilities after pinning Vite 7.3.8.
- `mise exec -- npm run build`: pass, including adapter production-exclusion check.
- `mise exec -- go test -race ./...`, `go vet ./...`: pass.
- `GOWORK=off mise exec -- go test ./...`: pass.
- Pinned Wails `generate module`: pass.
- Pinned Wails `build -skipbindings -s -nopackage`: blocked by absent
  GTK3/GIO/WebKit2GTK development libraries.
- Playwright browser artifact installation and first screenshot review in progress;
  browser/native/live API acceptance are not interchangeable.

## Risks
Native application unvalidated. No remote configured: local review unit only,
not a hosted PR. Server health is liveness, not proof of authentication or readiness.
