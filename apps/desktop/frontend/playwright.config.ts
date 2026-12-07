import { defineConfig } from "@playwright/test";
// Override when another process already owns the default test port.
const port = process.env.PLAYWRIGHT_PORT ?? "4173";
const url = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  use: {
    baseURL: url,
    browserName: "chromium",
    channel: "chromium",
    viewport: { width: 1440, height: 960 },
    deviceScaleFactor: 1,
    locale: "en-US",
    timezoneId: "UTC",
    colorScheme: "light",
    contextOptions: { reducedMotion: "reduce" },
  },
  expect: { toHaveScreenshot: { maxDiffPixels: 0, animations: "disabled" } },
  webServer: {
    command: `npm run test:browser -- --port ${port}`,
    url,
    reuseExistingServer: false,
  },
});
