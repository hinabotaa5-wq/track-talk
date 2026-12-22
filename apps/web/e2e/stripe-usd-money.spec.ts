import { expect, test, type Page } from "@playwright/test";
import { checkUSConsents, completeFirstSignIn, payOnStripeCheckout, stubCloudinaryUpload, usTestCard, video } from "./stripe/checkout";

// 返金・部分返金・チャージバック演習の USD E2E（本体 #2075、2026-12-19 運営者決定）。
// ここでは画面から4件の注文を Stripe テストモードで支払うところまでを行う。支払いのあとの返金・異議の確認は
// e2e/stripe/money-drill.mjs が、Stripe の API・使い捨ての DB・tick で行う（Web に鍵を渡さないため分けている）。
//   B：スタンダード。Checkout の請求先をアイダホ州にする（申込みはオレゴン州）→ 製品の流れのまま全額返金になる。
//   C：プレミアム（動画2本＝単位2つ）→ 部分返金の確認に使う。
//   D1・D2：スタンダード。Stripe の「支払い後に異議申し立てになる」テストカードで払う → チャージバック演習に使う。
// 実行は .github/workflows/e2e-stripe.yml の checkout-usd だけ（stripe-usd-payment.spec.ts と Check DB のあと）。
test.skip(process.env.STRIPE_E2E !== "1", "Stripe テストモードの鍵と一緒に e2e-stripe.yml で実行する");
test.describe.configure({ mode: "serial" });

// Stripe のテストカード：支払いは成功し、そのあと異議申し立て（不正利用）になる。
const disputeCard = "4000000000000259";

// e2e/stripe/seed-usd-money.sql が入れる米国のコーチ。
const coaches = {
  mismatch: "44444444-4444-4444-8444-444444444444",
  premium: "55555555-5555-4555-8555-555555555555",
  disputeSubmit: "66666666-6666-4666-8666-666666666666",
  disputeWon: "77777777-7777-4777-8777-777777777777",
};

// 申込みの州（申告どおりオレゴン州）。Checkout の請求先も、B 以外は同じ住所にする。
const oregon = { line1: "1 SW Main St", city: "Portland", state: "OR", postal: "97204" };
const idaho = { line1: "150 N Capitol Blvd", city: "Boise", state: "ID", postal: "83702" };

// stripe-usd-payment.spec.ts で同意・種目・生まれた年は済んでいる。単独で走らせたときだけ、最初のログインの手順を通す。
async function signIn(page: Page) {
  await page.goto("/login?next=/coaching");
  await page.getByPlaceholder("メール").fill("runner@example.com");
  await page.getByPlaceholder("パスワード").fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  await expect(page).not.toHaveURL(/\/login/, { timeout: 30_000 });
  // 同意がまだの利用者には、ログインのあとで同意の画面が出る。
  const consent = await page.getByRole("heading", { name: "利用にあたっての同意" })
    .waitFor({ timeout: 10_000 }).then(() => true, () => false);
  if (consent) await completeFirstSignIn(page, { usResident: true });
}

// 確認画面：請求先住所（申告どおりオレゴン州）を入れ、米国向けの同意をして、Stripe Checkout へ進む。
// 本体 #2248 以降、確認画面の請求先住所がそのまま Checkout に事前入力される。州の違う請求先（B）は、
// 確認画面で申告州（オレゴン）と違う州の住所を入れて作る（Stripe の州＝請求先、申告州＝オレゴンで食い違う）。
async function confirmAndGoToCheckout(page: Page, total: string, billing: typeof oregon = oregon) {
  const address = page.getByTestId("us-tax-quote-form");
  await expect(address).toBeVisible({ timeout: 30_000 });
  await address.getByLabel("氏名").fill("TrackTalk E2E");
  await address.getByLabel("住所").fill(billing.line1);
  await address.getByLabel("市区町村").fill(billing.city);
  await expect(address.getByLabel("州")).toHaveValue("OR");
  if (billing.state !== "OR") await address.getByLabel("州").selectOption(billing.state);
  await address.getByLabel("ZIPコード").fill(billing.postal);
  await checkUSConsents(page);
  const confirm = page.getByRole("button", { name: "確定してお支払いへ" });
  await expect(confirm).toBeEnabled({ timeout: 30_000 });
  await expect(page.getByText(total).first()).toBeVisible();
  await confirm.click();
}

async function pay(page: Page, card: string, billing: typeof oregon) {
  await payOnStripeCheckout(page, { card, country: "アメリカ合衆国", postal: billing.postal, threeDSecure: true,
    // 確認画面の請求先住所が事前入力され、入れ直しなしで支払う（本体 #2248）。
    prefilled: { name: "TrackTalk E2E", line1: billing.line1, city: billing.city, state: billing.state } });
  // 支払いのあとは決済状況のページに戻る。注文の確定（または返金の経路）は Webhook で決まるので、ここでは戻ったことだけを見る。
  await expect(page).toHaveURL(/\/coaching\/checkout\/[0-9a-f-]{36}$/, { timeout: 90_000 });
}

async function buyStandard(page: Page, coachID: string, card: string, billing: typeof oregon) {
  await stubCloudinaryUpload(page);
  await signIn(page);
  await page.goto(`/coaching/new?coach=${coachID}`);
  await expect(page.getByText(/\$50\.00/).first()).toBeVisible({ timeout: 30_000 });
  await page.locator('input[type="file"]').setInputFiles({ name: "run.mp4", mimeType: "video/mp4", buffer: video });
  await page.getByLabel("動画の中でどの選手か").fill("手前のレーン、白いシャツ");
  await page.getByLabel("相談内容").fill("スタートの1歩目が詰まります。どこを直せばよいですか。");
  // 米国居住の選手が米国のコーチに申し込むときは、海外のコーチへのデータ提供の同意欄を出さない（2026-12-22 運営者決定）。
  await expect(page.getByRole("checkbox", { name: "上記を確認し、このコーチへのデータ提供に同意します" })).toHaveCount(0);
  // コーチの言語は登録国で決まる（本体 #2097）。米国コーチ（英語）×日本語表示の選手は言語が異なるため、翻訳同意も必須。
  await page.getByRole("checkbox", { name: "上記を確認し、この申込みのやり取りを翻訳することに同意します" }).check();
  await expect(page.getByRole("button", { name: "申込み内容を確認する" })).toBeEnabled({ timeout: 30_000 });
  await page.getByRole("button", { name: "申込み内容を確認する" }).click();
  await confirmAndGoToCheckout(page, "$50.00", billing);
  await pay(page, card, billing);
}

test("B：Checkout の請求先が申込みの州と違うスタンダードを支払う（全額返金の経路へ）", async ({ page }) => {
  test.setTimeout(240_000);
  await buyStandard(page, coaches.mismatch, usTestCard, idaho);
});

test("C：プレミアム（動画2本）を支払う（部分返金の確認に使う）", async ({ page }) => {
  test.setTimeout(240_000);
  await stubCloudinaryUpload(page);
  await signIn(page);
  await page.goto(`/coaching/new?coach=${coaches.premium}&plan=premium`);
  await expect(page.getByRole("heading", { name: "プレミアムを申し込む" })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText(/\$80\.00/).first()).toBeVisible({ timeout: 30_000 });
  const unit1 = page.getByTestId("premium-unit").first();
  await unit1.locator('input[type="file"]').setInputFiles({ name: "race.mp4", mimeType: "video/mp4", buffer: video });
  await unit1.getByLabel("動画の中でどの選手か").fill("手前のレーン、白いシャツ");
  await unit1.getByLabel("この動画について見てほしいこと").fill("加速局面で前傾を保つことを意識している。接地の仕方を見てほしい。");
  await page.getByTestId("premium-add-unit").click();
  const unit2 = page.getByTestId("premium-unit").nth(1);
  await unit2.locator('input[type="file"]').setInputFiles({ name: "race2.mp4", mimeType: "video/mp4", buffer: video });
  await unit2.getByLabel("動画の中でどの選手か").fill("手前のレーン、白いシャツ");
  await unit2.getByLabel("この動画について見てほしいこと").fill("中盤の姿勢を見てほしい。");
  // 米国居住の選手が米国のコーチに申し込むときは、海外のコーチへのデータ提供の同意欄を出さない（2026-12-22 運営者決定）。
  await expect(page.getByRole("checkbox", { name: /このコーチへのデータ提供に同意します/ })).toHaveCount(0);
  // コーチの言語は登録国で決まる（本体 #2097）。米国コーチ（英語）×日本語表示の選手は言語が異なるため、翻訳同意も必須。
  await page.getByRole("checkbox", { name: "上記を確認し、この申込みのやり取りを翻訳することに同意します" }).check();
  const next = page.getByRole("button", { name: "申込み内容を確認する" });
  await expect(next).toBeEnabled({ timeout: 30_000 });
  await next.click();
  await confirmAndGoToCheckout(page, "$80.00");
  await pay(page, usTestCard, oregon);
});

test("D1：異議申し立てになるカードでスタンダードを支払う（凍結と証拠提出の演習）", async ({ page }) => {
  test.setTimeout(240_000);
  await buyStandard(page, coaches.disputeSubmit, disputeCard, oregon);
});

test("D2：異議申し立てになるカードでスタンダードを支払う（決着の演習）", async ({ page }) => {
  test.setTimeout(240_000);
  await buyStandard(page, coaches.disputeWon, disputeCard, oregon);
});
