import { expect, test, type Page } from "@playwright/test";

test.beforeEach(async ({ context }) => {
  // Keep the browser isolated from live auth, password checks, email, and analytics.
  await context.route("**/*", (route) => {
    const host = new URL(route.request().url()).hostname;
    if (host === "localhost" || host === "127.0.0.1") return route.continue();
    if (host === "api.pwnedpasswords.com") return route.fulfill({ body: "" });
    return route.abort();
  });
});

async function submitEmailRegistration(page: Page) {
  await page.getByPlaceholder("メール", { exact: true }).fill("a01@example.test");
  await page.getByPlaceholder("パスワード（8文字以上）").fill("synthetic-signup-password");
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "登録", exact: true }).click();
  await expect(page).toHaveURL(/\/register\/sent$/);
}

test("JP registration keeps email and Google and requires no date of birth", async ({ page }) => {
  const submissions: unknown[] = [];
  await page.route("**/v1/auth/signup", async (route) => {
    submissions.push(route.request().postDataJSON());
    await route.fulfill({ json: { status: "accepted" } });
  });
  await page.goto("/register");
  await page.getByLabel("居住国").selectOption("JP");
  await expect(page.getByRole("button", { name: "Googleで登録" })).toBeVisible();
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  await submitEmailRegistration(page);
  expect(submissions).toEqual([expect.objectContaining({ country: "JP" })]);
  expect(submissions[0]).not.toHaveProperty("date_of_birth");
  expect(submissions[0]).not.toHaveProperty("age_proof");
});

test("US requires a state and holds email signup until the age check passes", async ({ page }) => {
  const submissions: unknown[] = [];
  const ages: unknown[] = [];
  await page.route("**/v1/auth/signup", async (route) => {
    submissions.push(route.request().postDataJSON());
    await route.fulfill({ json: { status: "accepted" } });
  });
  await page.route("**/v1/age-assessments", async (route) => {
    ages.push(route.request().postDataJSON());
    if (ages.length === 1) {
      await route.fulfill({ status: 422, json: { error: { code: "age_below_threshold", message: "ご利用いただけません" } } });
    } else {
      await route.fulfill({ json: { age_proof: "synthetic-age-proof" } });
    }
  });
  await page.goto("/register");
  await page.getByLabel("居住国").selectOption("US");
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
  await expect(page.locator('optgroup[label="米国50州とワシントンDC"] option')).toHaveCount(51);
  await page.getByLabel("居住している州・地域").selectOption("DC");
  await expect(page.getByRole("button", { name: "Googleで登録" })).toHaveCount(0);
  await page.getByLabel("生年月日").fill("2008-12-14");
  await page.getByRole("button", { name: "年齢を確認" }).click();
  await expect(page.getByRole("alert")).toHaveText("ご利用いただけません");
  await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
  await page.getByLabel("生年月日").fill("2008-12-13");
  await page.getByRole("button", { name: "年齢を確認" }).click();
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  await submitEmailRegistration(page);
  expect(ages).toEqual([
    { country: "US", state: "DC", date_of_birth: "2008-12-14" },
    { country: "US", state: "DC", date_of_birth: "2008-12-13" },
  ]);
  expect(submissions).toEqual([expect.objectContaining({ country: "US", state: "DC", age_proof: "synthetic-age-proof" })]);
  expect(submissions[0]).not.toHaveProperty("date_of_birth");
});

for (const declaration of ["PR", "other"] as const) {
  test(`registration stops for ${declaration}`, async ({ page }) => {
    await page.goto("/register");
    await page.getByLabel("居住国").selectOption(declaration === "PR" ? "US" : "other");
    if (declaration === "PR") await page.getByLabel("居住している州・地域").selectOption("PR");
    await expect(page.getByRole("alert")).toHaveText("この居住地からは登録できません");
    await expect(page.getByLabel("生年月日")).toHaveCount(0);
    await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: /登録/ })).toHaveCount(0);
  });
}
