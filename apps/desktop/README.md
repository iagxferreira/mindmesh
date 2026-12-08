# Mindmesh desktop

Go 1.27.2, Node 26.12.0, Wails 2.17.1. Commands below run from this directory
(`mise exec --` selects the repository toolchain).

```sh
mise exec -- make help          # default target; no side effects
mise exec -- make install       # explicit npm ci
mise exec -- make browsers      # explicit Chromium download, no apt/sudo
mise exec -- make check
mise exec -- make test          # real Go bridge + HTTP fixtures, race + vet
mise exec -- make test-ui       # React behavior + reviewed screenshot comparisons
mise exec -- make test-visual   # comparisons only, never accepts new baselines
mise exec -- make dev           # native host dependencies required
mise exec -- make build         # production frontend and native binary
mise exec -- make bindings      # regenerate from safe Go actions
```

Production builds require the frontend build first (Go embeds `frontend/dist`).
No environment variables are required to run the app, and nothing is stored in
the browser: choose the server in the interface. Run the independent API with its documented environment
and use HTTPS, or literal loopback HTTP during local development. The browser
test server is **not** the desktop application. Only Vite's explicit
`test` mode imports the injected adapter; production builds check its exclusion.
The generated `wailsjs` files come from the pinned Wails CLI.

Linux native builds need GTK3 and WebKitGTK development packages and a display.
`dev`, `build`, `bindings` and `check` pass `-tags webkit2_41` for hosts with
WebKitGTK 4.1 (Ubuntu 24.04). Override with `make build WAILS_TAGS=` on 4.0 hosts.
`make browser-dev` deliberately shows a missing-desktop-bridge error on submission; it is not an auth fallback.
Browser screenshots use Playwright 1.65.2 / Chromium revision 1255
(159.0.8154.6), bundled Geist 5.2.8 fonts, 1440×960, UTC, en-US and device scale 1.
Do not update baselines without opening and reviewing every changed image.

## Session and testing boundaries

Go owns the shared client and a private in-memory token. React submits passwords
from uncontrolled forms, clears them immediately, and receives safe metadata
only. Authentication must pass session and inbox checks before Fast Track opens.
Logout always clears Go memory, with a warning if server revocation fails.
Server changes clear the session before validating/contacting the new address.
Restarting the process requires server selection and login again.

Playwright fixtures exercise React, **not** native Wails IPC or real backend
authentication. Go `httptest` cases exercise the actual bridge/shared HTTP client
with valid contract responses, failures, redirects, expiry, and revocation.
Full API/PostgreSQL acceptance belongs to the coordinated integration run.
An opt-in real-API bridge check is available:
`MINDMESH_DESKTOP_TEST_URL=http://127.0.0.1:8080 mise exec -- make test`.
Use an **isolated development API** with open registration: every run creates
a fresh uniquely named workspace (no delete API exists), revokes its sessions,
and checks login/inbox/revocation. Without that variable this test is skipped.
It does not validate native IPC, migrations, or database isolation.

Optional test variables: `MINDMESH_DESKTOP_TEST_URL` (above) and
`PLAYWRIGHT_PORT` (default 4173, set it if that port is busy).

`make test` compiles the Go bridge and test files directly, so it works before
building frontend assets. Whole-module `go test -tags webkit2_41 ./...` additionally requires
`make frontend-build`, because `main.go` embeds the production frontend.

## Approvals and notifications

While signed in, the Go bridge lists requests every 10 seconds, even when the
window is minimized, and sends one OS notification per request and state that
waits on you. Notifications name the sender, never message content. "Once" is
remembered until the app exits, so a restart notifies again for pending items.
Nothing is checked after sign out or exit.

Linux uses the freedesktop D-Bus notification service through Wails. Without
that service the app works but shows no notifications; Wails always reports
them as "available" on Linux. On 2026-12-08, on GNOME Shell 46 / X11, a hidden
Wails 2.17.1 test program sent one and D-Bus showed the call reaching the
service. Nobody visually confirmed the banner, and the full app was not run.

## Native smoke checklist (not yet recorded)

On a supported host: run `make dev`, select a real running API, register, verify
returned workspace/user and empty inbox, logout, log back in, refresh, disconnect
the server, inspect actionable errors, restore the server, logout, and restart.
Verify login is required after restart and no credentials appear in storage or
logs. Test Tab/Shift-Tab/Enter, pending controls, expired sessions, duplicate slug,
changing server, and failed revocation. With a v2 API and two accounts, walk the
four approval steps and confirm a notification appears while minimized. Record the platform/WebKit/Wails versions.
Browser results cannot mark this checklist complete.

## Add Mindmesh to the Linux app launcher

`make install-app` builds the app and installs it for the current user as
`~/.local/bin/mindmesh-desktop`, with its icon and `.desktop` entries, so the
launcher, dock and Alt-Tab show the Mindmesh icon (also for `make dev`).
`make uninstall-app` removes them.
