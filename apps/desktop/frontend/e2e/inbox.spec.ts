import { test, expect, type Page } from "@playwright/test";

async function open(page: Page, fixture: Window["__fixture"] = {}) {
  await page.clock.install({ time: new Date("2026-12-07T12:00:00Z") });
  await page.addInitScript(
    (f) => {
      window.__fixture = f;
    },
    { requests: true, ...fixture },
  );
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
  await page.getByLabel("Workspace slug").fill("example-workspace");
  await page.getByLabel("Email address").fill("alex@example.com");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
  await page.getByRole("button", { name: "Sign in →" }).click();
  await expect(title(page)).toHaveText(
    "Can we reuse the existing retry policy?",
  );
}
const title = (page: Page) => page.locator("#request-title");
const item = (page: Page, name: string) =>
  page.getByRole("button", { name: new RegExp(name.replace("?", "\\?")) });
const tab = (page: Page, name: string) =>
  page.getByRole("button", { name: new RegExp(`^${name} \\d`) });

test("tabs list what needs you, and agent text stays plain text", async ({
  page,
}) => {
  let dialogs = 0;
  page.on("dialog", () => dialogs++);
  await open(page);
  await expect(tab(page, "Needs you")).toHaveText("Needs you 2");
  await expect(item(page, "events endpoint")).toHaveCount(0);
  await expect(
    page.getByText("<img src=x onerror=alert(1)> **not markup**"),
  ).toBeVisible();
  await expect(page.locator(".detail img")).toHaveCount(0);
  expect(dialogs).toBe(0);
  await tab(page, "All").click();
  await item(page, "events endpoint").click();
  await expect(page.getByText("Only they can respond.")).toBeVisible();
  await expect(page.getByLabel("Your answer")).toHaveCount(0);
  await item(page, "Node version").click();
  await expect(page.getByText("Node 26.")).toBeVisible();
});
test("answering closes the request", async ({ page }) => {
  await open(page);
  await expect(
    page.getByRole("button", { name: "Send answer" }),
  ).toBeDisabled();
  await page.getByLabel("Your answer").fill("Use a separate budget.");
  await page.getByRole("button", { name: "Send answer" }).click();
  await expect(page.getByText("Answered by Alex Example")).toBeVisible();
  await expect(page.getByLabel("Your answer")).toHaveCount(0);
  await expect(page.getByText("Your unsent text")).toHaveCount(0);
  await expect(tab(page, "Needs you")).toHaveText("Needs you 1");
});
test("declining requires a reason", async ({ page }) => {
  await open(page);
  await page.getByRole("button", { name: "Decline…" }).click();
  await expect(
    page.getByRole("button", { name: "Send decline" }),
  ).toBeDisabled();
  await page.getByLabel("Reason for declining").fill("Not my area.");
  await page.getByRole("button", { name: "Send decline" }).click();
  await expect(page.getByText("Declined by Alex Example")).toBeVisible();
});
test("defer moves a request aside and resume brings it back", async ({
  page,
}) => {
  await open(page);
  await page.getByRole("button", { name: "1 day" }).click();
  await expect(tab(page, "Deferred")).toHaveText("Deferred 1");
  await expect(tab(page, "Needs you")).toHaveText("Needs you 1");
  await expect(page.getByText("Deferred until Dec 8, 2026")).toBeVisible();
  await page.getByRole("button", { name: "Resume now" }).click();
  await expect(tab(page, "Needs you")).toHaveText("Needs you 2");
});
test("losing the race keeps the typed answer", async ({ page }) => {
  await open(page, { actionError: "REQUEST_NOT_OPEN" });
  await page.getByLabel("Your answer").fill("My careful answer.");
  await page.getByRole("button", { name: "Send answer" }).click();
  await expect(page.getByRole("alert")).toContainText("already answered");
  await expect(page.getByText("Sam got there first.")).toBeVisible();
  await expect(page.getByLabel("Your unsent text")).toHaveValue(
    "My careful answer.",
  );
  await page.clock.runFor(11000);
  await expect(page.getByLabel("Your unsent text")).toHaveValue(
    "My careful answer.",
  );
});
test("a failed send and switching screens keep the draft", async ({ page }) => {
  await open(page, { actionError: "UNAVAILABLE" });
  await page.getByLabel("Your answer").fill("Draft to keep.");
  await page.getByRole("button", { name: "Send answer" }).click();
  await expect(page.getByRole("alert")).toContainText("Try again");
  await expect(page.getByLabel("Your answer")).toHaveValue("Draft to keep.");
  await page.getByRole("button", { name: "Members", exact: true }).click();
  await page.getByRole("button", { name: "Fast Track" }).click();
  await expect(page.getByLabel("Your answer")).toHaveValue("Draft to keep.");
  await item(page, "signing key").click();
  await expect(page.getByLabel("Your answer")).toHaveValue("");
});
test("refreshes every 10 seconds only while visible, without disturbing typing", async ({
  page,
}) => {
  await open(page);
  await page.getByLabel("Your answer").fill("Still typing");
  const calls = () => page.evaluate(() => window.__fixture!.inboxCalls!);
  await page.evaluate(() => {
    window.__fixture!.incoming = true;
  });
  await page.clock.runFor(10000);
  await expect(item(page, "A newer question")).toBeVisible();
  await expect(title(page)).toHaveText(
    "Can we reuse the existing retry policy?",
  );
  await expect(page.getByLabel("Your answer")).toHaveValue("Still typing");
  await expect(page.getByLabel("Your answer")).toBeFocused();
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "hidden",
    });
  });
  const before = await calls();
  await page.clock.runFor(60000);
  expect(await calls()).toBe(before);
  await page.evaluate(() => {
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect.poll(calls).toBe(before + 1);
});
test("signing out drops requests and drafts", async ({ page }) => {
  await open(page);
  await page.getByLabel("Your answer").fill("Secret draft");
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
  await expect(page.getByText("retry policy")).toHaveCount(0);
  expect(
    await page.evaluate(() => localStorage.length + sessionStorage.length),
  ).toBe(0);
});
test("inbox visual", async ({ page }) => {
  await open(page);
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await expect(page).toHaveScreenshot("inbox.png");
});
test("lost race visual at a small window", async ({ page }) => {
  await page.setViewportSize({ width: 900, height: 700 });
  await open(page, { actionError: "REQUEST_NOT_OPEN" });
  await page.getByLabel("Your answer").fill("My careful answer.");
  await page.getByRole("button", { name: "Send answer" }).click();
  await expect(page.getByLabel("Your unsent text")).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await expect(page).toHaveScreenshot("inbox-not-open.png");
});
