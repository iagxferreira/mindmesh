import { test, expect, type Page } from "@playwright/test";
async function connect(page: Page) {
  await page.goto("/");
  await page.getByLabel("Server URL").fill("https://mindmesh.example.com");
  await page.getByRole("button", { name: "Connect to server" }).click();
  await page
    .getByRole("button", { name: "Create a workspace", exact: true })
    .click();
}
async function fill(page: Page) {
  await page
    .getByLabel("Workspace name", { exact: true })
    .fill("Example workspace");
  await page
    .getByLabel("Workspace slug", { exact: true })
    .fill("example-workspace");
  await page.getByLabel("Your name", { exact: true }).fill("Alex Example");
  await page
    .getByLabel("Email address", { exact: true })
    .fill("alex@example.com");
  await page.getByLabel("Password", { exact: true }).fill("test-password-only");
}
test("registration returns verified workspace metadata; password is cleared", async ({
  page,
}) => {
  await connect(page);
  await fill(page);
  await page.getByRole("button", { name: "Create workspace" }).click();
  await expect(
    page.getByRole("heading", { name: "Fast Track", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Session and empty inbox verified"),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Your inbox is clear" }),
  ).toBeVisible();
  expect(
    await page.evaluate(() => [localStorage.length, sessionStorage.length]),
  ).toEqual([0, 0]);
});
test("duplicate slug visual retains safe fields, not passwords", async ({
  page,
}) => {
  await page.addInitScript(() => {
    window.__fixture = { authError: "TENANT_SLUG_TAKEN" };
  });
  await connect(page);
  await fill(page);
  await page.getByRole("button", { name: "Create workspace" }).click();
  await expect(page.getByRole("alert")).toBeFocused();
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
  await expect(
    page.getByLabel("Workspace slug", { exact: true }),
  ).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByLabel("Workspace name", { exact: true })).toHaveValue(
    "Example workspace",
  );
  await expect(page).toHaveScreenshot("registration-duplicate.png");
});
for (const code of [
  "VALIDATION_ERROR",
  "REGISTRATION_DISABLED",
  "UNAVAILABLE",
]) {
  test(`registration ${code} is actionable and never authenticates`, async ({
    page,
  }) => {
    await page.addInitScript((code) => {
      window.__fixture = { authError: code };
    }, code);
    await connect(page);
    await fill(page);
    await page.getByRole("button", { name: "Create workspace" }).click();
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
    await expect(
      page.getByRole("heading", { name: "Fast Track", exact: true }),
    ).toHaveCount(0);
  });
}
test("registration loading prevents repeated submission", async ({ page }) => {
  await page.addInitScript(() => {
    window.__fixture = { delay: 600 };
  });
  await connect(page);
  await fill(page);
  await page.getByRole("button", { name: "Create workspace" }).click();
  await expect(
    page.getByRole("button", { name: "Creating workspace…" }),
  ).toBeDisabled();
  await expect(page.getByLabel("Password", { exact: true })).toHaveValue("");
});
test("registration form visual", async ({ page }) => {
  await connect(page);
  await page.evaluate(() => document.fonts.ready);
  await expect(page).toHaveScreenshot("registration.png");
});

test("password rule is stated on registration but not on login", async ({
  page,
}) => {
  await connect(page);
  const password = page.getByLabel("Password", { exact: true });
  await expect(password).toHaveAttribute("minlength", "12");
  await expect(password).toHaveAccessibleDescription(
    "Use at least 12 characters. Your password is not saved on this device.",
  );
  await page
    .getByRole("button", { name: "Back to sign in", exact: true })
    .click();
  await expect(password).not.toHaveAttribute("minlength");
  await expect(password).toHaveAccessibleDescription(
    "Your password is not saved on this device.",
  );
});
