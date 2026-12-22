import { expect, test } from "@playwright/test";
import { checkUSConsents, payOnStripeCheckout, signInAsNewAdult, stubCloudinaryUpload, usTestCard, video } from "./stripe/checkout";

// USD 決済 E2E（2026-12-14、米国開放前の通し確認）：米国居住の選手がスタンダードをドルで申し込み、
// 確認画面で請求先住所と税額・総額を確かめ → Stripe Checkout（テストモード・USD）で支払い →
// Stripe の Webhook（checkout.session.completed）で注文が確定し、依頼がコーチに届く、までを確かめる。
// 円の E2E（stripe-payment.spec.ts）と違い、ドルの注文は戻った画面では確定しない（確定は Webhook だけ）。
// Webhook は e2e-stripe.yml で Stripe CLI（stripe listen）がこのジョブの API へ転送する。
// 本物の Stripe（テストモードの鍵）・本物の API と DB で動かす。動画の送信先（Cloudinary）だけは差し替える。
// 実行は .github/workflows/e2e-stripe.yml だけ。米国購入スイッチ（US_PURCHASE_ENABLED）と開放ゲートは、そのジョブの使い捨て API・DB の中だけで開ける。
test.skip(process.env.STRIPE_E2E !== "1", "Stripe テストモードの鍵と一緒に e2e-stripe.yml で実行する");

// e2e/stripe/seed-usd.sql が入れる米国のコーチ（スタンダード $50.00）。
const coachID = "33333333-3333-4333-8333-333333333333";

test("米国居住の選手がスタンダードをドルで支払い、Webhook で注文が確定して依頼がコーチに届く", async ({ page }) => {
  test.setTimeout(240_000);
  await stubCloudinaryUpload(page);
  await signInAsNewAdult(page, { usResident: true });

  await page.goto(`/coaching/new?coach=${coachID}`);
  // 米国居住の人には、ドルの参考価格（税別）が出る。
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

  // 確認画面：請求先住所を入れると、サーバが税額と総額を返す。オレゴン州は sales tax がないので $50.00 のまま。
  const address = page.getByTestId("us-tax-quote-form");
  await expect(address).toBeVisible({ timeout: 30_000 });
  await address.getByLabel("氏名").fill("TrackTalk E2E");
  await address.getByLabel("住所").fill("1 SW Main St");
  await address.getByLabel("市区町村").fill("Portland");
  await expect(address.getByLabel("州")).toHaveValue("OR");
  await address.getByLabel("ZIPコード").fill("97204");
  await checkUSConsents(page);
  const confirm = page.getByRole("button", { name: "確定してお支払いへ" });
  await expect(confirm).toBeEnabled({ timeout: 30_000 });
  await expect(page.getByText("$50.00").first()).toBeVisible();
  await confirm.click();

  // Stripe の画面は表示言語（日本語）で開く。ドルの決済は 3D セキュアを要求するので、確認が出たら完了させる。
  await payOnStripeCheckout(page, { card: usTestCard, country: "アメリカ合衆国", postal: "97204", threeDSecure: true,
    // 確認画面の請求先住所が事前入力され、入れ直しなしで支払える（本体 #2248）。
    prefilled: { name: "TrackTalk E2E", line1: "1 SW Main St", city: "Portland", state: "OR" } });

  // 支払いのあとは決済状況のページに戻る。注文は Webhook が届いた時点で確定するので、確定が表示されるまで読み直す。
  await expect(page).toHaveURL(/\/coaching\/checkout\/[0-9a-f-]{36}$/, { timeout: 90_000 });
  await expect.poll(async () => {
    await page.reload();
    return page.getByRole("status").filter({ hasText: /お支払いを(確認しました|確認中です)。/ }).textContent({ timeout: 20_000 }).catch(() => "");
  }, { timeout: 90_000, intervals: [3_000] }).toBe("お支払いを確認しました。");
  await expect(page.getByText("総額 $50.00")).toBeVisible();
  // 注文の確定（in_progress）・依頼の割り当て（in_review）・クーポンや容量の消費は、e2e-stripe.yml のこのあとの手順で DB を見て確かめる。
});
