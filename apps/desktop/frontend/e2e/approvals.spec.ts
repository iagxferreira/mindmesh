import { test, expect, type Page } from "@playwright/test";

async function open(page: Page, fixture: Window["__fixture"] = {}) {
  await page.clock.install({ time: new Date("2026-12-07T12:00:00Z") });
  await page.addInitScript(
    (f) => {
      window.__fixture = f;
    },
    { agents: true, ...fixture },
  );
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
  await page.getByLabel("Workspace slug").fill("example-workspace");
  await page.getByLabel("Email address").fill("alex@example.com");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
  await page.getByRole("button", { name: "Sign in →" }).click();
  await expect(page.locator("#request-title")).toBeVisible();
}
const item = (page: Page, name: string) =>
  page.locator(".queue-item").filter({ hasText: name });
const tab = (page: Page, name: string) =>
  page.getByRole("button", { name: new RegExp(`^${name} \\d`) });
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const sent = (page: Page) => page.evaluate(() => window.__fixture!.approvals);

test("the queue separates what waits on you from what waits on others", async ({
  page,
}) => {
  await open(page);
  await expect(tab(page, "Needs you")).toHaveText("Needs you 4");
  await expect(tab(page, "Waiting")).toHaveText("Waiting 2");
  await tab(page, "Waiting").click();
  await item(page, "who owns billing").click();
  await expect(
    page.getByText("Waiting for Sam Lee to approve receiving it."),
  ).toBeVisible();
  await expect(button(page, "Decline…")).toHaveCount(0);
  await item(page, "what is the timeout").click();
  await expect(page.getByText("You can also answer it yourself")).toBeVisible();
  await expect(button(page, "Send answer")).toBeVisible();
});

for (const [name, action, status, id, after] of [
  [
    "which queue",
    "Approve and send",
    "awaiting_send",
    "1",
    "Waiting for Sam Lee to approve receiving it.",
  ],
  [
    "where are the logs",
    "Approve for my agent",
    "awaiting_receipt",
    "2",
    "Your agent can now read this",
  ],
  [
    "is the cache safe",
    "Accept reply",
    "awaiting_acceptance",
    "4",
    "Answered by Sam Lee",
  ],
]) {
  test(`${status} is approved by keyboard with the shown status`, async ({
    page,
  }) => {
    await open(page);
    await item(page, name).click();
    await button(page, action).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByText(after)).toBeVisible();
    expect(await sent(page)).toEqual([[id, status, ""]]);
    await expect(tab(page, "Needs you")).toHaveText("Needs you 3");
  });
}

test("the edited draft reply is what gets approved", async ({ page }) => {
  await open(page);
  await item(page, "retries tuned").click();
  const draft = page.getByLabel("Draft reply");
  await expect(draft).toHaveValue("Five attempts with backoff.");
  await draft.fill("");
  await expect(button(page, "Approve reply")).toBeDisabled();
  await draft.fill("Three attempts.");
  await page.clock.runFor(11000);
  await expect(draft).toHaveValue("Three attempts.");
  await button(page, "Approve reply").click();
  await expect(page.getByText("Unaccepted reply from")).toBeVisible();
  await expect(page.getByText("Three attempts.")).toBeVisible();
  expect(await sent(page)).toEqual([["3", "awaiting_reply", "Three attempts."]]);
});

test("declining a step requires a reason", async ({ page }) => {
  await open(page);
  await item(page, "where are the logs").click();
  await button(page, "Decline…").click();
  await expect(button(page, "Send decline")).toBeDisabled();
  await page.getByLabel("Reason for declining").fill("Not for agents.");
  await button(page, "Send decline").click();
  await expect(page.getByText("Declined by Alex Example")).toBeVisible();
  await expect(page.getByLabel("Your unsent text")).toHaveCount(0);
});

test("a stale approval keeps the edit and shows what happened", async ({
  page,
}) => {
  await open(page, { actionError: "STALE" });
  await item(page, "retries tuned").click();
  await page.getByLabel("Draft reply").fill("My edit.");
  await button(page, "Approve reply").click();
  await expect(page.getByRole("alert")).toContainText("already");
  await expect(page.getByText("No longer needed.")).toBeVisible();
  await expect(page.getByLabel("Your unsent text")).toHaveValue("My edit.");
});

for (const [name, shot] of [
  ["which queue", "approve-send.png"],
  ["where are the logs", "approve-receipt.png"],
  ["retries tuned", "approve-reply.png"],
  ["is the cache safe", "accept-reply.png"],
  ["who owns billing", "waiting-on-others.png"],
]) {
  test(`${shot} visual`, async ({ page }) => {
    await open(page);
    if (shot === "waiting-on-others.png") await tab(page, "Waiting").click();
    await item(page, name).click();
    await page.evaluate(() => document.fonts.ready);
    await page.mouse.move(0, 0);
    await expect(page).toHaveScreenshot(shot);
  });
}

// Delivers a server-side change through the next inbox refresh.
async function change(page: Page, id: string, update: object) {
  await page.evaluate(
    ([id, update]) => {
      window.__fixture!.patch = { [id as string]: update as object };
    },
    [id, update],
  );
  await button(page, "Refresh inbox").click();
}
const unsentText = (page: Page) => page.getByLabel("Your unsent text");

test("discarding a stale reply edit removes it", async ({ page }) => {
  await open(page);
  await item(page, "retries tuned").click();
  await page.getByLabel("Draft reply").fill("My edit.");
  await change(page, "3", { status: "awaiting_acceptance" });
  await expect(unsentText(page)).toHaveValue("My edit.");
  await button(page, "Discard").click();
  await expect(unsentText(page)).toHaveCount(0);
});

test("discarding other text keeps the live reply edit", async ({ page }) => {
  await open(page);
  await tab(page, "Waiting").click();
  await item(page, "what is the timeout").click();
  await page.getByLabel("Your answer").fill("Typed before the draft.");
  await change(page, "7", { status: "awaiting_reply" });
  await page.getByLabel("Draft reply").fill("Live edit.");
  await button(page, "Discard").click();
  await expect(unsentText(page)).toHaveCount(0);
  await expect(page.getByLabel("Draft reply")).toHaveValue("Live edit.");
});

test("declining a reply drops the edit", async ({ page }) => {
  await open(page);
  await item(page, "retries tuned").click();
  await page.getByLabel("Draft reply").fill("My edit.");
  await button(page, "Decline…").click();
  await page.getByLabel("Reason for declining").fill("No.");
  await button(page, "Send decline").click();
  await expect(page.getByText("Declined by Alex Example")).toBeVisible();
  await expect(unsentText(page)).toHaveCount(0);
});

test("answering drops an earlier reply edit", async ({ page }) => {
  await open(page);
  await item(page, "retries tuned").click();
  await page.getByLabel("Draft reply").fill("My edit.");
  await change(page, "3", { status: "open", answer: null });
  await page.getByLabel("Your answer").fill("Final.");
  await button(page, "Send answer").click();
  await expect(page.getByText("Answered by Alex Example")).toBeVisible();
  await expect(unsentText(page)).toHaveCount(0);
});

test("a status change briefly holds the new submit button", async ({
  page,
}) => {
  await open(page);
  await item(page, "where are the logs").click();
  await button(page, "Approve for my agent").focus();
  await page.clock.pauseAt(new Date("2026-12-07T12:01:00Z"));
  await change(page, "2", {
    status: "awaiting_reply",
    answer: {
      body: "Unread draft.",
      responder: { id: "x", name: "Alex Example" },
      createdAt: "2026-12-07T12:00:00Z",
    },
  });
  await page.clock.runFor(10);
  await expect(button(page, "Approve reply")).toBeDisabled();
  await expect(button(page, "Approve reply")).not.toBeFocused();
  await page.keyboard.press("Enter");
  await page.clock.runFor(1500);
  await expect(button(page, "Approve reply")).toBeEnabled();
  expect(await sent(page)).toBeUndefined();
});

test("a missing reply cannot be accepted", async ({ page }) => {
  await open(page, { patch: { "4": { answer: null } } });
  await item(page, "is the cache safe").click();
  await expect(button(page, "Accept reply")).toBeDisabled();
});

test("a deferred step leaves Needs you until resumed", async ({ page }) => {
  await open(page);
  await item(page, "where are the logs").click();
  await button(page, "1 day").click();
  await expect(tab(page, "Needs you")).toHaveText("Needs you 3");
  await expect(tab(page, "Deferred")).toHaveText("Deferred 1");
  await button(page, "Resume now").click();
  await expect(tab(page, "Needs you")).toHaveText("Needs you 4");
});

test("the addressee can defer while waiting on the other person", async ({
  page,
}) => {
  await open(page);
  await item(page, "how are retries tuned").click();
  await button(page, "Approve reply").click();
  await button(page, "1 day").click();
  await expect(tab(page, "Deferred")).toHaveText("Deferred 1");
  await expect(tab(page, "Waiting")).toHaveText("Waiting 2");
  await button(page, "Resume now").click();
  await expect(tab(page, "Waiting")).toHaveText("Waiting 3");
});
