import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  use: {
    baseURL: "http://127.0.0.1:4173",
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
    command: "npm run test:browser",
    url: "http://127.0.0.1:4173",
    reuseExistingServer: false,
  },
});
