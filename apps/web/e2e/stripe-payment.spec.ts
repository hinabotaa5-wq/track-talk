import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Frame, type Page } from "@playwright/test";

// 決済 E2E（#1423 項目1、2026-12-08 運営者決定）：スタンダードの申込みを、Stripe テストモードの支払い画面まで画面から通す。
// 申込み → 確認 → Stripe Checkout（テストカード）→ 申込みページに戻る → 支払いの同期で依頼がコーチに届く、までを確かめる。
// 本物の Stripe（テストモードの鍵）・本物の API と DB で動かす。動画の送信先（Cloudinary）だけは差し替える。
// 実行は .github/workflows/e2e-stripe.yml だけ（鍵は Environment「Stripe test」のシークレット）。
test.skip(process.env.STRIPE_E2E !== "1", "Stripe テストモードの鍵と一緒に e2e-stripe.yml で実行する");

// e2e/stripe/seed.sql が入れるコーチ。
const coachID = "22222222-2222-4222-8222-222222222222";
const video = readFileSync(join(process.cwd(), "public/samples/vertical.mp4"));
// Stripe の日本発行のテストカード（Visa）。発行国が JP 以外のカードは仮押さえのあとで取り消される（本体 #796）ので、4242… は使わない。
const jpTestCard = "4000003920000003";

// ブラウザから Cloudinary への動画の送信を差し替え、署名された public_id をそのまま返す。
async function stubCloudinaryUpload(page: Page) {
  await page.route("https://api.cloudinary.com/**", async (route) => {
    const form = route.request().postDataBuffer()?.toString("latin1") ?? "";
    const publicID = /name="public_id"\r\n\r\n([^\r]+)/.exec(form)?.[1] ?? "";
    await route.fulfill({ json: { public_id: publicID, resource_type: "video", type: "authenticated", format: "mp4", bytes: video.length, duration: 5 } });
  });
}

// 最初のログインで、同意・ニックネーム・種目・生まれた年を済ませる（login-post.spec.ts と同じ流れ）。
async function signInAsNewAdult(page: Page) {
  await page.goto("/login?next=/coaching");
  await page.getByPlaceholder("メール").fill("runner@example.com");
  await page.getByPlaceholder("パスワード").fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  await expect(page.getByRole("heading", { name: "利用にあたっての同意" })).toBeVisible({ timeout: 20_000 });
  await page.getByRole("checkbox", { name: "利用規約・コミュニティガイドライン・プライバシーポリシーに同意する" }).check();
  await page.getByRole("checkbox", { name: "保護者も同意しています" }).check();
  await page.getByRole("button", { name: "同意して続ける" }).click();
  await expect(page.getByRole("heading", { name: "ニックネームと種目を決めよう" })).toBeVisible({ timeout: 20_000 });
  await page.getByPlaceholder("ニックネーム").fill("けっさい");
  await page.getByRole("button", { name: "100m", exact: true }).click();
  // 成人で登録する（未成年の購入前チェックはこのテストの対象外。purchase-notice.spec.ts で見る）。
  await page.getByLabel("生まれた年").selectOption("1995");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page).not.toHaveURL(/\/me\/profile/, { timeout: 20_000 });
}

// Stripe Checkout（checkout.stripe.com）で支払う。
// 実画面では、メール・カード・請求先・Link の欄と「支払う」ボタンが、ページの中の iframe の中にある（run 48017458714 で確認）。
// トップの文書からは届かないので、「カード番号」の欄がある frame を探して、その中で操作する。欄は Stripe の画面の表示名（日本語）で探す。
async function checkoutFormFrame(page: Page): Promise<Frame> {
  let found: Frame | undefined;
  await expect.poll(async () => {
    for (const frame of page.frames()) {
      if (await frame.getByRole("textbox", { name: "カード番号" }).count().catch(() => 0)) {
        found = frame;
        return true;
      }
    }
    return false;
  }, { timeout: 60_000 }).toBe(true);
  return found!;
}

async function payOnStripeCheckout(page: Page) {
  await expect(page).toHaveURL(/^https:\/\/checkout\.stripe\.com\//, { timeout: 30_000 });
  const form = await checkoutFormFrame(page);
  await form.getByRole("textbox", { name: "メールアドレス" }).fill("runner@example.com");
  await form.getByRole("textbox", { name: "カード番号" }).fill(jpTestCard);
  await form.getByRole("textbox", { name: "有効期限 (月/年)" }).fill("12 / 34");
  await form.getByRole("textbox", { name: "セキュリティコード" }).fill("123");
  const name = form.getByRole("textbox", { name: "カードに記載された名前" });
  if (await name.count()) await name.fill("TrackTalk E2E");
  // 請求先の国は接続元から推定される（CI は米国）。日本にそろえる。
  const country = form.getByRole("combobox", { name: "国", exact: true });
  if (await country.count()) await country.selectOption({ label: "日本" });
  const postal = form.getByRole("textbox", { name: "郵便番号" });
  if (await postal.isVisible()) await postal.fill("1000001");
  // Link（Stripe の情報保存）は最初からチェックが入っていて、電話番号を求められる。外して使わない。
  const save = form.getByRole("checkbox", { name: "次回以降のチェックアウトを迅速にするために情報を保存" });
  if (await save.isChecked().catch(() => false)) await save.uncheck();
  await form.getByRole("button", { name: "支払う", exact: true }).click();
}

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

  await payOnStripeCheckout(page);

  // 支払いのあとは申込みページ（?paid=1）に戻り、画面が Stripe の状態を読み直して依頼を進める（Webhook は使わない）。
  await expect(page).toHaveURL(/\/coaching\/requests\/[0-9a-f-]{36}\?paid=1/, { timeout: 60_000 });
  // 支払いの確認が終わり、申込みの内容が出る。依頼がコーチに届いた（in_review）ことと、
  // 支払いが仮押さえ（authorized）になったことは、e2e-stripe.yml のこのあとの手順で DB を見て確かめる。
  await expect(page.getByText("お支払いを確かめています。このままお待ちください。")).toHaveCount(0, { timeout: 60_000 });
  await expect(page.getByRole("region", { name: "依頼内容" })).toContainText("手前のレーン、白いシャツ", { timeout: 30_000 });
  await expect(page.getByText("お支払い待ち", { exact: true })).toHaveCount(0);
});
