import { expect, test } from "@playwright/test";
import { jpTestCard, payOnStripeCheckout, signInAsNewAdult, stubCloudinaryUpload, video } from "./stripe/checkout";

// 決済 E2E（#1423 項目1、2026-12-08 運営者決定）：スタンダードの申込みを、Stripe テストモードの支払い画面まで画面から通す。
// 申込み → 確認 → Stripe Checkout（テストカード）→ 申込みページに戻る → 支払いの同期で依頼がコーチに届く、までを確かめる。
// 本物の Stripe（テストモードの鍵）・本物の API と DB で動かす。動画の送信先（Cloudinary）だけは差し替える。
// 実行は .github/workflows/e2e-stripe.yml だけ（鍵は Environment「Stripe test」のシークレット）。
test.skip(process.env.STRIPE_E2E !== "1", "Stripe テストモードの鍵と一緒に e2e-stripe.yml で実行する");

// e2e/stripe/seed.sql が入れるコーチ。
const coachID = "22222222-2222-4222-8222-222222222222";

test("スタンダードの申込みを Stripe テストモードで支払い、依頼がコーチに届く", async ({ page }) => {
  test.setTimeout(180_000);
  await stubCloudinaryUpload(page);
  await signInAsNewAdult(page);

  // コーチ詳細からの入口と同じく、コーチを指定して申込フォームを開く。
  await page.goto(`/coaching/new?coach=${coachID}`);
  // 指定したコーチが受付中として選ばれると、確認へ進むボタンが押せるようになる。
  await expect(page.getByRole("button", { name: "申込み内容を確認する" })).toBeEnabled({ timeout: 30_000 });
  await page.locator('input[type="file"]').setInputFiles({ name: "run.mp4", mimeType: "video/mp4", buffer: video });
  await page.getByLabel("動画の中でどの選手か").fill("手前のレーン、白いシャツ");
  await page.getByLabel("相談内容").fill("スタートの1歩目が詰まります。どこを直せばよいですか。");
  await page.getByRole("button", { name: "申込み内容を確認する" }).click();
  // 確認画面に、指定したコーチと料金が出る。
  await expect(page.getByText("E2E コーチ").first()).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "確定してお支払いへ" }).click();

  await payOnStripeCheckout(page, { card: jpTestCard, country: "日本", postal: "1000001" });

  // 支払いのあとは申込みページ（?paid=1）に戻り、画面が Stripe の状態を読み直して依頼を進める（Webhook は使わない）。
  await expect(page).toHaveURL(/\/coaching\/requests\/[0-9a-f-]{36}\?paid=1/, { timeout: 60_000 });
  // 支払いの確認が終わり、申込みの内容が出る。依頼がコーチに届いた（in_review）ことと、
  // 支払いが仮押さえ（authorized）になったことは、e2e-stripe.yml のこのあとの手順で DB を見て確かめる。
  await expect(page.getByText("お支払いを確かめています。このままお待ちください。")).toHaveCount(0, { timeout: 60_000 });
  await expect(page.getByRole("region", { name: "依頼内容" })).toContainText("手前のレーン、白いシャツ", { timeout: 30_000 });
  await expect(page.getByText("お支払い待ち", { exact: true })).toHaveCount(0);
});
