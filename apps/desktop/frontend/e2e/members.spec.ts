import { test, expect, type Page } from "@playwright/test";

const code = "mmi_TEST0nly0invite0code0000000000000000000000";

async function connect(page: Page, fixture: Window["__fixture"] = {}) {
  await page.addInitScript((f) => {
    window.__fixture = f;
  }, fixture);
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
}
async function signIn(page: Page) {
  await page.getByLabel("Workspace slug").fill("example-workspace");
  await page.getByLabel("Email address").fill("alex@example.com");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
  await page.getByRole("button", { name: "Sign in →" }).click();
}
async function fillJoin(page: Page) {
  await page.getByRole("button", { name: "Join with invite code" }).click();
  await page.getByLabel("Workspace slug").fill("example-workspace");
  await page.getByLabel("Invite code").fill(code);
  await page.getByLabel("Your name").fill("Alex Example");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
}
async function openMembers(page: Page) {
  await connect(page);
  await signIn(page);
  await page.getByRole("button", { name: "Members", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Members", exact: true }),
  ).toBeFocused();
  await expect(page.getByText("sam@example.com")).toBeVisible();
}
const stored = (page: Page) =>
  page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]),
  );

test("join with a code opens a member inbox without admin navigation", async ({
  page,
}) => {
  await connect(page, { role: "member" });
  await fillJoin(page);
  await page.getByRole("button", { name: "Join workspace" }).click();
  await expect(page.getByRole("heading", { name: "Fast Track" })).toBeFocused();
  await expect(page.getByRole("button", { name: "Members" })).toHaveCount(0);
  expect(await stored(page)).not.toContain("mmi_");
});
test("invalid invitation is actionable and clears the password", async ({
  page,
}) => {
  await connect(page, { authError: "INVALID_INVITATION" });
  await fillJoin(page);
  await page.getByRole("button", { name: "Join workspace" }).click();
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(page.getByRole("alert")).toContainText("new one");
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
  await expect(page.getByLabel("Invite code")).toHaveValue(code);
});
test("join form visual", async ({ page }) => {
  await connect(page);
  await page.getByRole("button", { name: "Join with invite code" }).click();
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await expect(page).toHaveScreenshot("join.png");
});
test("a temporary password must be replaced before anything else", async ({
  page,
}) => {
  await connect(page, { mustChange: true, role: "member" });
  await signIn(page);
  await expect(
    page.getByRole("heading", { name: "Choose your own password" }),
  ).toBeFocused();
  await expect(page.getByRole("heading", { name: "Fast Track" })).toHaveCount(
    0,
  );
  const submit = async (current: string, next: string, repeat = next) => {
    await page.getByLabel("Temporary password").fill(current);
    await page.getByLabel("New password", { exact: true }).fill(next);
    await page.getByLabel("Repeat new password").fill(repeat);
    await page.getByRole("button", { name: "Set password" }).click();
  };
  await submit("temporary-password", "a-new-password-1", "a-new-password-2");
  await expect(page.getByRole("alert")).toContainText("do not match");
  await submit("temporary-password", "temporary-password");
  await expect(page.getByRole("alert")).toContainText("differs");
  await submit("wrong-password", "a-new-password-1");
  await expect(page.getByRole("alert")).toContainText(
    "current password is incorrect",
  );
  await expect(page.getByLabel("New password", { exact: true })).toHaveValue(
    "",
  );
  await submit("temporary-password", "a-new-password-1");
  await expect(page.getByRole("heading", { name: "Fast Track" })).toBeFocused();
});
test("forced password change visual, and sign out is available", async ({
  page,
}) => {
  await connect(page, { mustChange: true });
  await signIn(page);
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await expect(page).toHaveScreenshot("change-password.png");
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
});
test("admin sees the invite code once, copies it, and it is not kept", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openMembers(page);
  await page.getByLabel("Invitee email").fill("new@example.com");
  await page.getByRole("button", { name: "Create invite code" }).click();
  await expect(page.getByText(code)).toBeVisible();
  await page.getByRole("button", { name: "Copy code" }).click();
  await expect(page.getByText("Copied.")).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(code);
  expect(await stored(page)).not.toContain("mmi_");
  await page.getByRole("button", { name: "Fast Track" }).click();
  await page.getByRole("button", { name: "Members", exact: true }).click();
  await expect(page.getByText("new@example.com")).toBeVisible();
  await expect(page.getByText(code)).toHaveCount(0);
});
test("admin revokes an invitation and adds an account", async ({ page }) => {
  await openMembers(page);
  await page
    .getByRole("button", { name: "Revoke invitation for sam@example.com" })
    .click();
  await expect(page.getByText("None.")).toBeVisible();
  await page.getByLabel("Name", { exact: true }).fill("Sam Example");
  await page.getByLabel("Account email").fill("sam@example.com");
  await page.getByLabel("Temporary password").fill("temporary-password");
  await page.getByRole("button", { name: "Add account" }).click();
  await expect(page.getByRole("status")).toContainText(
    "must change it when they first sign in",
  );
  await expect(page.getByText("Sam Example")).toBeVisible();
  await expect(page.getByLabel("Temporary password")).toHaveValue("");
});
test("duplicate email is reported and an expired session signs out", async ({
  page,
}) => {
  await openMembers(page);
  await page.evaluate(() => {
    window.__fixture = { teamError: "EMAIL_TAKEN" };
  });
  await page.getByLabel("Invitee email").fill("alex@example.com");
  await page.getByRole("button", { name: "Create invite code" }).click();
  await expect(page.getByRole("alert")).toContainText("already belongs");
  await page.evaluate(() => {
    window.__fixture = { teamError: "UNAUTHENTICATED" };
  });
  await page.getByRole("button", { name: "Create invite code" }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
  await expect(page.getByText("sam@example.com")).toHaveCount(0);
});
test("members visual with a new invite code", async ({ page }) => {
  await openMembers(page);
  await page.getByLabel("Invitee email").fill("new@example.com");
  await page.getByRole("button", { name: "Create invite code" }).click();
  await expect(page.getByText(code)).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  await page.mouse.move(0, 0);
  await expect(page).toHaveScreenshot("members-invite.png", { fullPage: true });
});
