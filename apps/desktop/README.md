# Mindmesh desktop

Go 1.27.2, Node 26.12.0, Wails 2.17.1. Commands below run from this directory
(`mise exec --` selects the repository toolchain).

```sh
cd frontend
mise exec -- npm ci
mise exec -- npm run build
mise exec -- npx playwright install chromium
mise exec -- npm run test:e2e
cd ..
mise exec -- go test -race ./...
mise exec -- go vet ./...
mise exec -- go run github.com/wailsapp/wails/v2/cmd/wails@v2.17.1 generate module
mise exec -- go run github.com/wailsapp/wails/v2/cmd/wails@v2.17.1 dev
```

Production builds require the frontend build first (Go embeds `frontend/dist`).
The browser test server is **not** the desktop application. Only Vite's explicit
`test` mode imports the injected adapter; production builds check its exclusion.
The generated `wailsjs` files come from the pinned Wails CLI.

Linux native build/smoke testing needs GTK3, WebKit2GTK and a display. Those are
not installed in the implementation environment. Browser screenshots use pinned
Playwright Chromium, bundled Geist fonts, 1440×960, UTC, en-US and device scale 1.
Do not update baselines without opening and reviewing every changed image.
