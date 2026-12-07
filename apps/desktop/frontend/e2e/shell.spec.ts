import { test, expect } from "@playwright/test";
test("keyboard server selection and loading", async ({ page }) => {
  await page.addInitScript(() => {
    window.__fixture = { delay: 400 };
  });
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Connect to your workspace" }),
  ).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByLabel("Server URL")).toBeFocused();
  await page.keyboard.type("https://mindmesh.example.com");
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("button", { name: "Connecting…" }),
  ).toBeDisabled();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
});
test("server failure is actionable and focused", async ({ page }) => {
  await page.addInitScript(() => {
    window.__fixture = { error: "offline" };
  });
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button").click();
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(page.getByRole("alert")).toContainText("Check the address");
});
test("missing native bridge never grants access", async ({ page }) => {
  await page.addInitScript(() => {
    window.__fixture = { missing: true };
  });
  await page.goto("/#/fast-track");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button").click();
  await expect(page.getByRole("alert")).toContainText("desktop app");
});
test("server selection visual", async ({ page }) => {
  await page.goto("/");
  await page.evaluate(() => document.fonts.ready);
  await expect(page).toHaveScreenshot("server.png");
});

test("a repeated failure takes focus again", async ({ page }) => {
  await page.addInitScript(() => {
    window.__fixture = { missing: true };
  });
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  const submit = page.getByRole("button", { name: "Connect to server" });
  await submit.click();
  await expect(page.getByRole("alert")).toBeFocused();
  await submit.click();
  await expect(page.getByRole("alert")).toBeFocused();
});
