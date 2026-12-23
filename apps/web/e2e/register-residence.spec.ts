import { expect, test, type BrowserContext, type Page } from "@playwright/test";
import { documentConsentVersions, usDocumentConsentVersions } from "../lib/document-consent";

test.beforeEach(async ({ context }) => {
  // Keep the browser isolated from live auth, password checks, email, and analytics.
  await context.route("**/*", (route) => {
    const host = new URL(route.request().url()).hostname;
    if (host === "localhost" || host === "127.0.0.1") return route.continue();
    if (host === "api.pwnedpasswords.com") return route.fulfill({ body: "" });
    return route.abort();
  });
});

// 開発サーバーの hydration 前に選ぶと React が選択を戻すことがあるため、
// 選択後の画面が出るまで選び直す。
async function selectCountry(page: Page, value: string, ready: () => Promise<void>) {
  await expect(async () => {
    await page.getByLabel("居住国").selectOption(value);
    await ready();
  }).toPass({ timeout: 15_000 });
}

async function submitEmailRegistration(page: Page) {
  await page.getByPlaceholder("メール", { exact: true }).fill("a01@example.test");
  await page.getByPlaceholder("パスワード（8文字以上）").fill("synthetic-signup-password");
  // 日本申告では日本語文書＋国外提供、米国申告では国外提供＋US 規約・プライバシー
  // （CHDPP は WA・NV のみ）に同意する。米国申告で日本語文書の同意は取らない（R-01）。
  for (const checkbox of await page.getByRole("checkbox").all()) await checkbox.check();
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
  await selectCountry(page, "JP", async () => {
    await expect(page.getByRole("button", { name: "Googleで登録" })).toBeVisible({ timeout: 1_000 });
  });
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: "利用規約・コミュニティガイドライン・プライバシーポリシーに同意する。" })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "国外への個人情報の提供に同意する", exact: true })).toBeVisible();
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
  await selectCountry(page, "US", async () => {
    await expect(page.getByLabel("居住している州・地域")).toBeVisible({ timeout: 1_000 });
  });
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
  await expect(page.locator('optgroup[label="米国50州とワシントンDC"] option')).toHaveCount(51);
  await page.getByLabel("居住している州・地域").selectOption("DC");
  await expect(page.getByRole("button", { name: "Googleで登録" })).toHaveCount(0);
  await page.getByLabel("生年月日").fill("2008-12-14");
  await page.getByRole("button", { name: "年齢を確認" }).click();
  await expect(page.getByText("ご利用いただけません", { exact: true })).toBeVisible();
  await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
  await page.getByLabel("生年月日").fill("2008-12-13");
  await page.getByRole("button", { name: "年齢を確認" }).click();
  await expect(page.getByLabel("生年月日")).toHaveCount(0);
  // 米国申告では日本語文書への同意を取らない（R-01）。DC は CHDPP の同意も出ない。
  await expect(page.getByRole("checkbox", { name: /利用規約・コミュニティガイドライン・プライバシーポリシー/ })).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: "国外への個人情報の提供に同意する", exact: true })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "米国向け利用規約と米国向けプライバシーポリシーに同意する" })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "消費者健康データプライバシーポリシーに同意する" })).toHaveCount(0);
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
    if (declaration === "PR") {
      await selectCountry(page, "US", async () => {
        await expect(page.getByLabel("居住している州・地域")).toBeVisible({ timeout: 1_000 });
      });
      await page.getByLabel("居住している州・地域").selectOption("PR");
    } else {
      await selectCountry(page, "other", async () => {
        await expect(page.getByText("この居住地からは登録できません", { exact: true })).toBeVisible({ timeout: 1_000 });
      });
    }
    await expect(page.getByText("この居住地からは登録できません", { exact: true })).toBeVisible();
    await expect(page.getByLabel("生年月日")).toHaveCount(0);
    await expect(page.getByPlaceholder("メール", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: /登録/ })).toHaveCount(0);
  });
}

type MockResidence = { country: string; state: string };

async function mockResidenceSettings(
  page: Page, context: BrowserContext, baseURL: string, initial: MockResidence,
) {
  // Use the local auth stub already started by the e2e workflow, including for the server-side proxy.
  const response = await context.request.post("http://127.0.0.1:54321/auth/v1/token");
  expect(response.ok()).toBe(true);
  const session = await response.json();
  const { user } = session;
  const cookie = Buffer.from(JSON.stringify(session)).toString("base64url");
  await context.addCookies([{ name: "sb-127-auth-token", value: "base64-" + cookie, url: baseURL }]);

  const posts: { path: string; body: Record<string, unknown> }[] = [];
  let residence = initial;
  let pending = false;
  await page.route("**/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname.replace(/^\/api/, "");
    let body: unknown = {};
    switch (path) {
      case "/v1/me":
        body = {
          id: user.id, event: "100m", mfa_required: false, overseas_consent: true, documents_consent: true,
          birth_year: 2000, birth_year_known: true,
        };
        break;
      case "/v1/me/residence":
        body = { ...residence, reassessment_pending: pending };
        break;
      case "/v1/me/consents/residence/start":
        posts.push({ path, body: route.request().postDataJSON() });
        pending = true;
        body = { reassessment_pending: true };
        break;
      case "/v1/me/consents/residence": {
        const submitted = route.request().postDataJSON();
        posts.push({ path, body: submitted });
        residence = { country: submitted.country, state: submitted.state };
        pending = false;
        body = { result: "adult" };
        break;
      }
    }
    await route.fulfill({ json: body });
  });
  await page.route("**/auth/v1/**", (route) => route.fulfill({ json: { user } }));
  await page.goto("/me/residence");
  await expect(page.getByRole("heading", { name: "居住国の変更" })).toBeVisible();
  await expect(page.getByLabel("居住国")).toHaveValue(initial.country);
  return posts;
}

test("residence JP→US requests an age check and submits the selected state and versions", async ({ page, context, baseURL }) => {
  const posts = await mockResidenceSettings(page, context, baseURL!, { country: "JP", state: "" });
  await selectCountry(page, "US", () => expect(page.getByLabel("居住している州・地域")).toBeVisible({ timeout: 1_000 }));
  await page.getByLabel("居住している州・地域").selectOption("DC");
  await page.getByLabel("生年月日").fill("2000-01-01");
  const checkboxes = page.getByRole("checkbox");
  // 米国への変更では日本語文書への同意を取らない（R-01）。US 文書の2件だけ。
  await expect(checkboxes).toHaveCount(2);
  await expect(page.getByRole("checkbox", { name: "利用規約とプライバシーポリシーに同意する" })).toHaveCount(0);
  for (const checkbox of await checkboxes.all()) await checkbox.check();
  expect(posts).toEqual([]);
  await page.getByRole("button", { name: "居住地を申告する" }).click();
  await expect(page.getByText("居住地の変更手続きが完了しました。")).toBeVisible();
  await expect(page.locator("dd")).toHaveText("米国 · District of Columbia");
  await expect(page.getByLabel("生年月日")).toHaveValue("");
  expect(posts).toEqual([
    { path: "/v1/me/consents/residence/start", body: { country: "US", state: "DC" } },
    { path: "/v1/me/consents/residence", body: {
      country: "US", state: "DC", date_of_birth: "2000-01-01", language: "ja",
      us_versions: usDocumentConsentVersions,
    } },
  ]);
});

test("residence US→JP needs only domestic consent", async ({ page, context, baseURL }) => {
  const posts = await mockResidenceSettings(page, context, baseURL!, { country: "US", state: "CA" });
  await selectCountry(page, "JP", () => expect(page.getByLabel("生年月日")).toHaveCount(0));
  await expect(page.getByRole("checkbox")).toHaveCount(1);
  await page.getByRole("checkbox", { name: "利用規約とプライバシーポリシーに同意する" }).check();
  await page.getByRole("button", { name: "居住地を申告する" }).click();
  await expect(page.getByText("居住地の変更手続きが完了しました。")).toBeVisible();
  await expect(page.locator("dd")).toHaveText("日本");
  expect(posts).toEqual([
    { path: "/v1/me/consents/residence/start", body: { country: "JP", state: "" } },
    { path: "/v1/me/consents/residence", body: {
      country: "JP", state: "", language: "ja",
      versions: { terms: documentConsentVersions.terms, privacy: documentConsentVersions.privacy },
    } },
  ]);
});

test("residence stops other countries and territories before sending anything", async ({ page, context, baseURL }) => {
  const posts = await mockResidenceSettings(page, context, baseURL!, { country: "JP", state: "" });
  const unsupported = page.getByRole("alert").filter({ hasText: "この居住地からは登録できません" });
  await selectCountry(page, "other", () => expect(unsupported).toBeVisible({ timeout: 1_000 }));
  await expect(page.getByRole("button", { name: "居住地を申告する" })).toBeDisabled();
  await selectCountry(page, "US", () => expect(page.getByLabel("居住している州・地域")).toBeVisible({ timeout: 1_000 }));
  await expect(page.locator('optgroup[label="米国の準州"] option')).toHaveCount(5);
  await page.getByLabel("居住している州・地域").selectOption("PR");
  await expect(unsupported).toBeVisible();
  await expect(page.getByRole("button", { name: "居住地を申告する" })).toBeDisabled();
  expect(posts).toEqual([]);
});
