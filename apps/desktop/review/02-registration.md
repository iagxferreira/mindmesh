## Outcome
Create a workspace and its administrator using the shared Go client. Bridge
keeps the token private, verifies returned identity plus session and empty inbox,
and exposes only safe metadata. UI clears submitted passwords on every attempt.

## Scope
- Included: matching new registration form, field hints, duplicate/disabled/
  validation/network errors, pending controls, protected bootstrap validation.
- Excluded: login/logout/Fast Track layout (next stacked slice), persistence.

## Dependencies
Base `feat/desktop-shell` at `f315a6e`; shared frozen API/client foundation.
Coordinator has a stricter shared client fix to integrate separately; not
cherry-picked here. This bridge independently validates success metadata.

## Verification
- `mise exec -- npm run build`: pass, adapter absent production.
- `mise exec -- go test -race ./...`, `go vet ./...`: pass; real `httptest`
  server + shared HTTP client, including invalid protected/bootstrap responses.
- Pinned Wails binding generation: pass.
- Playwright scenarios authored; execution initially blocked because pinned
  Chromium installation has not completed. Do not treat generated/unreviewed
  baselines as approval.
- Native Wails build blocked by missing GTK/GIO/WebKit2GTK; live PostgreSQL/API
  integration still delegated to coordinated integration.

## Risks
An ambiguous registration failure may already have created a workspace; no
automatic retry. UI advises signing in. No remote: description is local only.
