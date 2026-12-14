import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Frame, type Locator, type Page } from "@playwright/test";

// USD 決済 E2E：米国申告（CA）の申込みを、Stripe テストモードの USD Checkout
// まで画面から通し、Webhook（e2e-stripe.yml が Stripe CLI listen で CI 内の
// API へ実イベントを届ける）で注文が確定することまでを確かめる。
// 戻り画面（/coaching/checkout/[id]）の paid_at は Webhook の完了処理でだけ
// 立つため、「お支払いを確認しました。」の表示が Webhook 経由の確定の証拠になる。
// 本物の Stripe（テストモードの鍵）・本物の API と DB で動かす。動画の送信先
// （Cloudinary）だけは差し替える。US_PURCHASE_ENABLED は CI 内の使い捨て
// 環境でのみ有効化する（本番は OFF のまま）。
// 実行は .github/workflows/e2e-stripe.yml だけ（鍵は Environment「Stripe test」のシークレット）。
test.skip(process.env.STRIPE_E2E !== "1", "Stripe テストモードの鍵と一緒に e2e-stripe.yml で実行する");

// e2e/stripe/seed-usd.sql が入れるコーチ（USD $50.00）と申込者（米国 CA 申告）。
const coachID = "22222222-2222-4222-8222-222222222222";
const video = readFileSync(join(process.cwd(), "public/samples/vertical.mp4"));
// Stripe の米国発行のテストカード（Visa）。USD 経路には発行国条件がない。
const usTestCard = "4242424242424242";

// ブラウザから Cloudinary への動画の送信を差し替え、署名された public_id をそのまま返す。
async function stubCloudinaryUpload(page: Page) {
  await page.route("https://api.cloudinary.com/**", async (route) => {
    const form = route.request().postDataBuffer()?.toString("latin1") ?? "";
    const publicID = /name="public_id"\r\n\r\n([^\r]+)/.exec(form)?.[1] ?? "";
    await route.fulfill({ json: { public_id: publicID, resource_type: "video", type: "authenticated", format: "mp4", bytes: video.length, duration: 5 } });
  });
}

// 最初のログインで、同意（日本向け＋US 規約・プライバシー・CHDPP）・種目・
// 生まれた年を済ませる。米国申告済みのため同意チェックは3つ出る。
async function signInAsNewUSAdult(page: Page) {
  await page.goto("/login?next=/coaching");
  await page.getByPlaceholder("メール").fill("runner@example.com");
  await page.getByPlaceholder("パスワード").fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  await expect(page.getByRole("heading", { name: "利用にあたっての同意" })).toBeVisible({ timeout: 20_000 });
  // US 向けの同意欄は居住申告の取得後に現れる。3つそろうまで待ってから全て選ぶ。
  const checkboxes = page.getByRole("checkbox");
  await expect(checkboxes).toHaveCount(3, { timeout: 20_000 });
  for (const checkbox of await checkboxes.all()) await checkbox.check();
  await page.getByRole("button", { name: "同意して続ける" }).click();
  await expect(page.getByRole("heading", { name: "種目を決めよう" })).toBeVisible({ timeout: 20_000 });
  await page.getByRole("button", { name: "100m", exact: true }).click();
  await page.getByLabel("生まれた年").selectOption("1995");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page).not.toHaveURL(/\/me\/profile/, { timeout: 20_000 });
}

// Stripe Checkout（checkout.stripe.com）で支払う。欄は iframe の中にある
// （stripe-payment.spec.ts と同じ）。表示言語は日本語（申込時の言語）。
async function checkoutFormFrame(page: Page): Promise<Frame> {
  let found: Frame | undefined;
  await expect.poll(async () => {
    for (const frame of page.frames()) {
      const jp = await frame.getByRole("textbox", { name: "カード番号" }).count().catch(() => 0);
      const en = jp ? 0 : await frame.getByRole("textbox", { name: "Card number" }).count().catch(() => 0);
      if (jp || en) {
        found = frame;
        return true;
      }
    }
    return false;
  }, { timeout: 60_000 }).toBe(true);
  return found!;
}

async function textboxByNames(form: Frame, names: string[]): Promise<Locator> {
  for (const name of names) {
    const box = form.getByRole("textbox", { name });
    if (await box.count()) return box.first();
  }
  throw new Error(`textbox not found: ${names.join(" / ")}`);
}

// USD 経路は請求先住所の収集が必須（billing_address_collection=required）。
// 国・州の選択で欄が変わるため、選択と入力を2巡して空欄を埋める。
// 欄の特定は autocomplete / name / id / placeholder / aria-label で行う。
async function fillStripeBillingAddress(form: Frame) {
  for (let round = 0; round < 2; round++) {
    const selects = form.locator("select:visible");
    for (let i = 0; i < await selects.count(); i++) {
      const select = selects.nth(i);
      const values = await select.locator("option").evaluateAll((options) => options.map((o) => (o as HTMLOptionElement).value));
      const current = await select.inputValue().catch(() => "");
      if (values.includes("US") && current !== "US") {
        await select.selectOption("US").catch(() => {});
      } else if (values.includes("CA") && current !== "CA") {
        await select.selectOption("CA").catch(() => {});
      }
    }
    const inputs = form.locator("input:visible");
    for (let i = 0; i < await inputs.count(); i++) {
      const input = inputs.nth(i);
      const info = await input.evaluate((el) => {
        const e = el as HTMLInputElement;
        return {
          type: e.type, value: e.value, readOnly: e.readOnly, disabled: e.disabled,
          hint: [e.autocomplete, e.name, e.id, e.placeholder, e.getAttribute("aria-label") ?? ""].join(" ").toLowerCase(),
        };
      }).catch(() => null);
      if (!info || info.value || info.readOnly || info.disabled) continue;
      if (["checkbox", "radio", "hidden", "submit", "button"].includes(info.type)) continue;
      // メール・カード欄は呼び出し側で入力済み。ここでは触らない。
      if (/cc-|card|email|expir|cvc|security/.test(info.hint)) continue;
      let value = "";
      if (/postal|zip/.test(info.hint)) value = "94105";
      else if (/address-level1|state|province|region/.test(info.hint)) value = "CA";
      else if (/address-level2|city|locality/.test(info.hint)) value = "San Francisco";
      else if (/street|address-line1|line1|住所/.test(info.hint)) value = "100 Main St";
      else if (/address-line2|line2/.test(info.hint)) value = "Apt 1";
      else if (/tel|phone/.test(info.hint)) value = "4155550132";
      else if (/name/.test(info.hint)) value = "TrackTalk E2E";
      if (value) await input.fill(value).catch(() => {});
    }
  }
}

async function payOnStripeCheckout(page: Page) {
  await expect(page).toHaveURL(/^https:\/\/checkout\.stripe\.com\//, { timeout: 30_000 });
  const form = await checkoutFormFrame(page);
  // 請求額が USD $50.00 であることを画面でも確かめる（CA は sales tax 0）。
  await expect.poll(async () => {
    const texts = await Promise.all(page.frames().map((f) => f.locator("body").innerText().catch(() => "")));
    return texts.join("\n");
  }, { timeout: 30_000 }).toMatch(/(\$|US\$)50\.00|50\.00\s*USD/);
  await (await textboxByNames(form, ["メールアドレス", "Email"])).fill("runner@example.com");
  await (await textboxByNames(form, ["カード番号", "Card number"])).fill(usTestCard);
  await (await textboxByNames(form, ["有効期限 (月/年)", "Expiration"])).fill("12 / 34");
  await (await textboxByNames(form, ["セキュリティコード", "CVC"])).fill("123");
  const name = form.getByRole("textbox", { name: "カードに記載された名前" });
  if (await name.count()) await name.first().fill("TrackTalk E2E");
  // Link（Stripe の情報保存）は外して使わない（電話番号を求められるため）。
  const save = form.getByRole("checkbox", { name: /情報を保存|Save my information/ });
  if (await save.count() && await save.first().isChecked().catch(() => false)) {
    await save.first().uncheck().catch(() => {});
  }
  await fillStripeBillingAddress(form);
  const payExact = form.getByRole("button", { name: "支払う", exact: true });
  if (await payExact.count()) {
    await payExact.first().click();
  } else {
    await form.getByRole("button", { name: /支払う|Pay/ }).last().click();
  }
}

test("米国申告のスタンダード申込みを USD で支払い、Webhook で注文が確定する", async ({ page }) => {
  test.setTimeout(240_000);
  await stubCloudinaryUpload(page);
  await signInAsNewUSAdult(page);

  await page.goto(`/coaching/new?coach=${coachID}`);
  await expect(page.getByRole("button", { name: "申込み内容を確認する" })).toBeEnabled({ timeout: 30_000 });
  // 米国申告では USD の税別価格が出る。
  await expect(page.getByText(/\$50\.00/).first()).toBeVisible({ timeout: 30_000 });
  await page.locator('input[type="file"]').setInputFiles({ name: "run.mp4", mimeType: "video/mp4", buffer: video });
  await page.getByLabel("動画の中でどの選手か").fill("手前のレーン、白いシャツ");
  await page.getByLabel("相談内容").fill("スタートの1歩目が詰まります。どこを直せばよいですか。");
  // 海外（米国）コーチへのデータ提供の特定同意。
  const foreignConsent = page.getByTestId("foreign-coach-consent").getByRole("checkbox");
  await expect(foreignConsent).toBeVisible({ timeout: 30_000 });
  await foreignConsent.check();
  await page.getByRole("button", { name: "申込み内容を確認する" }).click();

  // 確認画面：請求先住所（CA）を入れて sales tax 見積り（税0・総額 $50.00）を確定し、
  // US 規約・プライバシーと CHDPP へ同意する。
  await expect(page.getByText("E2E コーチ").first()).toBeVisible({ timeout: 30_000 });
  await page.locator('input[name="billing_name"]').fill("TrackTalk E2E");
  await page.locator('input[name="billing_line1"]').fill("100 Main St");
  await page.locator('input[name="billing_city"]').fill("San Francisco");
  await expect(page.locator('select[name="billing_state"]')).toHaveValue("CA");
  await page.locator('input[name="billing_zip"]').fill("94105");
  const usConsents = page.getByRole("checkbox");
  await expect(usConsents).toHaveCount(2, { timeout: 30_000 });
  for (const checkbox of await usConsents.all()) await checkbox.check();
  const confirm = page.getByRole("button", { name: "確定してお支払いへ" });
  // 見積り（P $50.00・T $0.00・総額 $50.00）が返るまで確定ボタンは押せない。
  await expect(confirm).toBeEnabled({ timeout: 30_000 });
  await expect(page.getByText("$50.00").first()).toBeVisible();
  await confirm.click();

  await payOnStripeCheckout(page);

  // 支払い後は決済状況ページに戻る。paid_at は Webhook の完了処理でだけ立つので、
  // 再読み込みしながら「お支払いを確認しました。」になるまで待つことが
  // Stripe CLI listen 経由の実 Webhook で注文確定したことの確認になる。
  await expect(page).toHaveURL(/\/coaching\/checkout\/[0-9a-f-]{36}/, { timeout: 60_000 });
  await expect.poll(async () => {
    await page.reload();
    return page.getByText("お支払いを確認しました。").count();
  }, { timeout: 120_000, intervals: [2_000] }).toBeGreaterThan(0);
  await expect(page.getByText("$50.00").first()).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("この支払い画面の受付は終了しました。")).toHaveCount(0);
});
