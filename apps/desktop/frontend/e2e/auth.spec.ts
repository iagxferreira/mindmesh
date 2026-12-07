import { test, expect, type Page } from "@playwright/test";

async function connect(page: Page) {
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
}
async function login(page: Page) {
  await page
    .getByLabel("Workspace slug", { exact: true })
    .fill("example-workspace");
  await page
    .getByLabel("Email address", { exact: true })
    .fill("alex@example.com");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
  await page.getByRole("button", { name: "Sign in →", exact: true }).click();
}
test("login opens only verified empty inbox and logout guards back navigation", async ({
  page,
}) => {
  await connect(page);
  await login(page);
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeFocused();
  await expect(
    page.getByRole("heading", { name: "Your inbox is clear" }),
  ).toBeVisible();
  await expect(
    page.getByText("No requests in Example workspace."),
  ).toBeVisible();
  await expect(
    page.getByText("alex@example.com", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
  await page.evaluate(() => {
    location.hash = "/fast-track";
  });
  await expect(
    page.getByRole("heading", { name: "Your inbox is clear" }),
  ).toHaveCount(0);
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Connect to your workspace" }),
  ).toBeVisible();
  expect(
    await page.evaluate(() => [localStorage.length, sessionStorage.length]),
  ).toEqual([0, 0]);
});
test("wrong tenant/email/password visual shows generic error and clears only password", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { authError: "INVALID_CREDENTIALS" };
  });
  await connect(page);
  await login(page);
  await expect(page.getByRole("alert")).toContainText(
    "Workspace, email, or password is incorrect",
  );
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
  await expect(page.getByLabel("Email address", { exact: true })).toHaveValue(
    "alex@example.com",
  );
  await expect(page).toHaveScreenshot("login-invalid.png");
});
for (const code of ["UNAUTHENTICATED", "UNAVAILABLE", "RATE_LIMITED"]) {
  test(`authentication failure ${code} never opens inbox`, async ({ page }) => {
    await page.addInitScript((code) => {
      window.__fixture = { authError: code };
    }, code);
    await connect(page);
    await login(page);
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Fast Track", exact: true }),
    ).toHaveCount(0);
  });
}
test("empty or invalid bootstrap never grants protected view", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { invalidSession: true };
  });
  await connect(page);
  await login(page);
  await expect(page.getByRole("alert")).toContainText("could not be verified");
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toHaveCount(0);
});
test("expired protected request clears user and returns to sign in", async ({
  page,
}) => {
  await connect(page);
  await login(page);
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeVisible();
  await page.evaluate(() => {
    window.__fixture = { inboxError: "UNAUTHENTICATED" };
  });
  await page.getByRole("button", { name: "Refresh inbox" }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
  await expect(page.getByRole("alert")).toContainText("expired");
  await expect(page.getByText("alex@example.com", { exact: true })).toHaveCount(
    0,
  );
});
test("fixed local expiry clears protected view without interaction", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { expiresSoon: true };
  });
  await connect(page);
  await login(page);
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "Welcome back" })).toBeVisible(
    { timeout: 5000 },
  );
  await expect(page.getByRole("alert")).toContainText("expired");
});
test("outage during refresh offers retry and labels last verified inbox", async ({
  page,
}) => {
  await connect(page);
  await login(page);
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeVisible();
  await page.evaluate(() => {
    window.__fixture = { inboxError: "UNAVAILABLE" };
  });
  await page.getByRole("button", { name: "Refresh inbox" }).click();
  await expect(page.getByRole("alert")).toContainText("retry");
  await expect(
    page.getByText("Showing your last verified empty inbox"),
  ).toBeVisible();
  await page.evaluate(() => {
    window.__fixture = {};
  });
  await page.getByRole("button", { name: "Refresh inbox" }).click();
  await expect(page.getByRole("alert")).toHaveCount(0);
});
test("logout failure still removes authenticated UI and truthfully warns", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { logoutError: true };
  });
  await connect(page);
  await login(page);
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Welcome back" }),
  ).toBeVisible();
  await expect(page.getByRole("alert")).toContainText(
    "revocation was not confirmed",
  );
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toHaveCount(0);
});
test("change server clears state and password, and never reuses auth", async ({
  page,
}) => {
  await connect(page);
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
  await page.getByRole("button", { name: "Change server" }).click();
  await expect(
    page.getByRole("heading", { name: "Connect to your workspace" }),
  ).toBeVisible();
  await page.getByLabel("Server URL").fill("https://other.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toHaveCount(0);
});
test("keyboard login submits and focuses inbox; tab reaches refresh", async ({
  page,
}) => {
  await connect(page);
  await page.getByLabel("Workspace slug", { exact: true }).focus();
  await page.keyboard.type("example-workspace");
  await page.keyboard.press("Tab");
  await page.keyboard.type("alex@example.com");
  await page.keyboard.press("Tab");
  await page.keyboard.type("test-password-only");
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(
    page.getByRole("button", { name: "Refresh inbox" }),
  ).toBeFocused();
});
test("login pending disables credentials and server changes", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { delay: 700 };
  });
  await connect(page);
  await login(page);
  await expect(
    page.getByRole("button", { name: "Signing in…" }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Change server" }),
  ).toBeDisabled();
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
});
test("login visual", async ({ page }) => {
  await connect(page);
  await page.evaluate(() => document.fonts.ready);
  await expect(page).toHaveScreenshot("login.png");
});
test("empty Fast Track visual", async ({ page }) => {
  await connect(page);
  await login(page);
  await page.evaluate(() => document.fonts.ready);
  await expect(page).toHaveScreenshot("fast-track-empty.png");
});
test("loading visual", async ({ page }) => {
  await connect(page);
  await page.evaluate(() => {
    window.__fixture = { delay: 20000 };
  });
  await login(page);
  await expect(page).toHaveScreenshot("login-pending.png");
});
