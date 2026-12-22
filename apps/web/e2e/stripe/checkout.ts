import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Frame, type Page } from "@playwright/test";

// 決済 E2E（e2e-stripe.yml）の円・ドルの両方の spec が使う手順。

export const video = readFileSync(join(process.cwd(), "public/samples/vertical.mp4"));
// Stripe の日本発行のテストカード（Visa）。発行国が JP 以外のカードは仮押さえのあとで取り消される（本体 #796）ので、円の申込みでは 4242… は使わない。
export const jpTestCard = "4000003920000003";
// Stripe の米国発行のテストカード（Visa）。米国居住の申込みには発行国の条件がない。
export const usTestCard = "4242424242424242";

// ブラウザから Cloudinary への動画の送信を差し替え、署名された public_id をそのまま返す。
export async function stubCloudinaryUpload(page: Page) {
  await page.route("https://api.cloudinary.com/**", async (route) => {
    const form = route.request().postDataBuffer()?.toString("latin1") ?? "";
    const publicID = /name="public_id"\r\n\r\n([^\r]+)/.exec(form)?.[1] ?? "";
    await route.fulfill({ json: { public_id: publicID, resource_type: "video", type: "authenticated", format: "mp4", bytes: video.length, duration: 5 } });
  });
}

// 最初のログインで、同意・種目・生まれた年を済ませる（login-post.spec.ts と同じ流れ）。
// 米国居住として申告済みの人は日本語文書（利用規約・ガイドライン・プライバシーポリシー）に
// 同意しない（英語化 R-01）。同意画面のチェックは国外提供の同意と米国向けの同意
// （規約・プライバシーと CHDPP）の3つだけになる。
export async function signInAsNewAdult(page: Page, { usResident = false }: { usResident?: boolean } = {}) {
  await page.goto("/login?next=/coaching");
  await page.getByPlaceholder("メール").fill("runner@example.com");
  await page.getByPlaceholder("パスワード").fill("password1");
  await page.getByRole("button", { name: "ログイン", exact: true }).click();
  await completeFirstSignIn(page, { usResident });
}

// ログインのあとに出る同意の画面から、種目・生まれた年の登録までを済ませる。
export async function completeFirstSignIn(page: Page, { usResident = false }: { usResident?: boolean } = {}) {
  await expect(page.getByRole("heading", { name: "利用にあたっての同意" })).toBeVisible({ timeout: 20_000 });
  if (usResident) {
    await expect(page.getByRole("checkbox", { name: /利用規約・コミュニティガイドライン・プライバシーポリシー/ })).toHaveCount(0);
    await expect(page.getByRole("checkbox")).toHaveCount(3);
    await page.getByRole("checkbox", { name: "国外への個人情報の提供に同意する", exact: true }).check();
    await checkUSConsents(page);
  } else {
    await page.getByRole("checkbox", { name: "利用規約・コミュニティガイドライン・プライバシーポリシーと国外への個人情報の提供に同意する" }).check();
  }
  await page.getByRole("button", { name: "同意して続ける" }).click();
  await expect(page.getByRole("heading", { name: "種目を決めよう" })).toBeVisible({ timeout: 20_000 });
  await page.getByRole("button", { name: "100m", exact: true }).click();
  // 成人で登録する（未成年の購入前チェックはこのテストの対象外。purchase-notice.spec.ts で見る）。
  await page.getByLabel("生まれた年").selectOption("1995");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page).not.toHaveURL(/\/me\/profile/, { timeout: 20_000 });
}

// 米国向けの2つの同意（同意画面と申込みの確認画面に同じ形で出る）。
export async function checkUSConsents(page: Page) {
  await page.getByRole("checkbox", { name: "米国向け利用規約と米国向けプライバシーポリシーに同意する" }).check();
  await page.getByRole("checkbox", { name: "消費者健康データプライバシーポリシーに同意する" }).check();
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

export type CheckoutCard = {
  card: string;
  // 請求先の国（Stripe の画面の表示名）。接続元から推定された国と違うときだけ選び直す（CI は米国）。
  country: string;
  postal: string;
  // 3D セキュアの確認画面が出たら、テスト用の「完了」を押す（ドル決済は request_three_d_secure=any で要求する）。
  threeDSecure?: boolean;
  // 請求先住所を全部求められるとき（ドル決済の Checkout。run 49243188391 で確認）に入れる住所。州は2文字の記号。
  address?: { line1: string; city: string; state: string };
  // 確認画面の請求先住所が Checkout に事前入力されているはずのとき（ドル決済、本体 #2248）。
  // 住所は入れ直さず、事前入力・国 US・「請求先は配送先と同じ」を確かめてから、そのまま支払う。
  // postal を省くと、上の postal（請求先の郵便番号）と同じとみなす。
  prefilled?: { name: string; line1: string; city: string; state: string; postal?: string };
};

export async function payOnStripeCheckout(page: Page, { card, country, postal, threeDSecure = false, address, prefilled }: CheckoutCard) {
  await expect(page).toHaveURL(/^https:\/\/checkout\.stripe\.com\//, { timeout: 30_000 });
  const form = await checkoutFormFrame(page);
  const email = form.getByRole("textbox", { name: "メールアドレス" });
  if (await email.isEditable().catch(() => false)) await email.fill("runner@example.com");
  await form.getByRole("textbox", { name: "カード番号" }).fill(card);
  await form.getByRole("textbox", { name: "有効期限 (月/年)" }).fill("12 / 34");
  await form.getByRole("textbox", { name: "セキュリティコード" }).fill("123");
  if (prefilled) {
    const billing = await expectPrefilledAddress(form, { ...prefilled, postal: prefilled.postal ?? postal });
    if (address) {
      // 申込みの州と違う請求先で支払う経路（全額返金の確かめ）だけ、「請求詳細」の「変更」から請求先を入れ直す。
      // 「変更」で保存済みの住所の一覧と「新しい住所」が出る（run 50958792095）。「新しい住所」で入力欄を開く。
      await billing.getByRole("button", { name: "変更" }).click();
      const newAddress = billing.getByRole("button", { name: "新しい住所" });
      await newAddress.click();
      const line1Shown = () => form.getByRole("combobox", { name: /^住所/ }).last().isVisible().catch(() => false);
      if (!(await expect.poll(line1Shown, { timeout: 5_000 }).toBe(true).then(() => true, () => false))) {
        // 押しても開かなかったとき（run 50959285563）は、キーボードで押し直す。
        await newAddress.focus().catch(() => undefined);
        await newAddress.press("Enter").catch(() => undefined);
        await expect.poll(line1Shown, { timeout: 5_000 }).toBe(true).catch(() => undefined);
      }
      console.log(`[stripe-billing-edit] frames=${page.frames().map((f) => f.url().split(/[?#]/)[0]).join(" | ")}`);
      console.log(`[stripe-billing-edit] top=${(await page.locator("body").ariaSnapshot().catch(() => "")).split("\n").filter((l) => !/- option "/.test(l)).join("\n")}`);
      // 開いた欄の形を記録する（選択肢の長い一覧は省く）。
      await form.waitForTimeout(1_500);
      const tree = (await form.locator("body").ariaSnapshot().catch(() => "")).split("\n").filter((l) => !/- option "/.test(l)).join("\n");
      console.log(`[stripe-billing-edit]\n${tree}`);
      const names = form.getByRole("textbox", { name: /^(カードに記載された名前|氏名)$/ });
      if (await names.count()) await names.last().fill("TrackTalk E2E");
      const countries = form.getByRole("combobox", { name: /^(国|国または地域)$/ });
      if (await countries.count()) await countries.last().selectOption({ label: country });
    }
  } else {
    const name = form.getByRole("textbox", { name: /^(カードに記載された名前|氏名)$/ });
    if (await name.count()) await name.fill("TrackTalk E2E");
    const countrySelect = form.getByRole("combobox", { name: /^(国|国または地域)$/ });
    if (await countrySelect.count()) await countrySelect.selectOption({ label: country });
  }
  // Link（Stripe の情報保存）は最初からチェックが入っていて、電話番号を求められる。外して使わない。
  // 住所欄を開くための「支払う」より前に外す。run 49556545552 ではチェックが残ったまま
  // 「支払う」を押しても住所欄が開かなかったため、電話番号の未入力が先に止めた可能性を潰す。
  const save = form.getByRole("checkbox", { name: "次回以降のチェックアウトを迅速にするために情報を保存" });
  await uncheckLinkSave(form, save);
  const payButton = form.getByRole("button", { name: "支払う", exact: true });
  if (address) {
    // 住所は最初、候補を出す1つの欄（combobox「住所」）だけが出ていて、1行目・市区町村・州・郵便番号の欄は隠れている。
    // 一度「支払う」を押すと、未入力の欄が全部開く（run 49243188391・49243748221 で確認）。開いてから入れる。
    // 開かないときは、単一の住所欄に触れて手入力の導線（あれば）を押すか、住所を入れて候補を選ぶ。
    // 配送先欄（事前入力）と請求先欄の両方が出ているときは、後ろにある請求先欄を使う。
    const line1 = form.getByRole("combobox", { name: "住所 (1 行目)" }).last();
    if (!(await line1.isVisible({ timeout: 3_000 }).catch(() => false))) {
      // 事前入力のある経路では押さない（入力済みの住所のまま支払いが通ってしまう）。
      if (!prefilled) await payButton.click();
    }
    const expanded = await expect(line1).toBeVisible({ timeout: 10_000 }).then(() => true, () => false);
    if (!expanded) {
      const single = form.getByRole("combobox", { name: "住所", exact: true });
      if (await single.count()) {
        await single.click({ timeout: 5_000 }).catch(() => undefined);
        const manual = form.getByRole("button", { name: /手入力|手動|manual/i })
          .or(form.getByRole("link", { name: /手入力|手動|manual/i })).first();
        const manualShown = await manual.waitFor({ state: "visible", timeout: 3_000 }).then(() => true, () => false);
        if (manualShown) {
          await manual.click({ timeout: 5_000 }).catch(() => undefined);
        } else {
          await single.fill(`${address.line1}, ${address.city}, ${address.state} ${postal}`, { timeout: 5_000 }).catch(() => undefined);
          const manualShownAfterFill = await manual.waitFor({ state: "visible", timeout: 3_000 }).then(() => true, () => false);
          if (manualShownAfterFill) {
            await manual.click({ timeout: 5_000 }).catch(() => undefined);
          } else {
            const suggestion = form.getByRole("option").first();
            const suggestionShown = await suggestion.waitFor({ state: "visible", timeout: 5_000 }).then(() => true, () => false);
            if (suggestionShown) await suggestion.click({ timeout: 5_000 }).catch(() => undefined);
          }
        }
        await single.press("Escape", { timeout: 3_000 }).catch(() => undefined);
      }
      if (!(await line1.isVisible().catch(() => false))) {
        if (prefilled) throw new Error("請求詳細の「新しい住所」のあとに住所の1行目の欄が出ませんでした");
        await payButton.click().catch(() => undefined);
        await expect(line1).toBeVisible({ timeout: 15_000 });
      }
    }
    await line1.fill(address.line1);
    await line1.press("Escape");
    await form.getByRole("textbox", { name: "市区町村" }).last().fill(address.city);
    await form.getByRole("combobox", { name: "州" }).last().selectOption({ value: address.state });
  }
  if (!prefilled || address) {
    const postalBox = form.getByRole("textbox", { name: /郵便番号|ZIP/ }).last();
    if (await postalBox.isVisible().catch(() => false)) await postalBox.fill(postal);
  }
  // 支払いが進まないときの原因を CI のログで読めるように、Stripe の API が断った応答を記録する（テストモード、本体 #2248）。
  page.on("response", async (res) => {
    const host = new URL(res.url()).hostname;
    if (res.status() < 400 || !(host === "stripe.com" || host.endsWith(".stripe.com"))) return;
    const body = await res.text().catch(() => "");
    console.log(`[stripe-response] ${res.status()} ${res.url().split("?")[0]} ${body.slice(0, 600)}`);
  });
  await payButton.click();
  // 事前入力の画面（本体 #2248）では、カード欄の入力直後の1回目の「支払う」で何も起きないことがあった
  // （run 50956991732・50958203236：Stripe の API へのエラー応答も無く、画面はそのまま）。
  // 10秒たっても Checkout から離れず、3D セキュアの枠も出ず、ボタンが押せるままなら、もう一度だけ押す。
  for (let retry = 0; retry < 2; retry++) {
    const moved = await expect.poll(async () => !page.url().startsWith("https://checkout.stripe.com/") ||
      page.frames().some((f) => /3ds|authenticate|three[-_]?d/i.test(f.url())) ||
      !(await payButton.isEnabled().catch(() => false)), { timeout: 10_000 }).toBe(true).then(() => true, () => false);
    if (moved) break;
    console.log(`[stripe-pay-retry] ${retry + 1}`);
    await payButton.click().catch(() => undefined);
  }
  if (threeDSecure) {
    await completeTestThreeDSecure(page).catch(async (err) => {
      console.log(`[stripe-stuck] frames=${page.frames().map((f) => f.url().split("?")[0]).join(" | ")}`);
      console.log(`[stripe-stuck] form=${(await form.locator("body").innerText().catch(() => "")).replace(/\n+/g, " / ").slice(0, 3000)}`);
      throw err;
    });
  }
}

// 本体 #2248：確認画面の請求先住所が、Checkout の「配送」と「請求詳細」の両方に入力済み（要約の表示と「変更」ボタン）で
// 出ていて、請求先の入れ直しが要らないことを確かめる（run 50956441318 の実画面：どちらも氏名・1行目・「市, 州 ZIP US」の要約）。
// 返すのは「請求詳細」の欄。州の違う請求先で払う経路だけ、そこの「変更」から入れ直す。
async function expectPrefilledAddress(form: Frame, want: { name: string; line1: string; city: string; state: string; postal: string }) {
  const shipping = form.getByRole("group", { name: "配送", exact: true });
  const billing = form.getByRole("group", { name: "請求詳細", exact: true });
  // 画面の文言（配送欄の見出し・説明）を記録する（デジタル提供と矛盾しないかの確認用、本体 #2248 方針7）。住所はテスト用の架空のもの。
  const text = await form.locator("body").innerText().catch(() => "");
  console.log(`[stripe-checkout-prefill]\n${text}`);
  for (const group of [shipping, billing]) {
    await expect(group).toBeVisible({ timeout: 20_000 });
    await expect(group.getByRole("heading", { name: want.name, exact: true })).toBeVisible();
    await expect(group.getByText(want.line1, { exact: true })).toBeVisible();
    await expect(group.getByText(`${want.city}, ${want.state} ${want.postal} US`, { exact: true })).toBeVisible();
    await expect(group.getByRole("button", { name: "変更" })).toBeVisible();
  }
  // 請求先の入力欄（1行目）は開いていない＝入れ直しを求められていない。
  await expect(form.getByRole("combobox", { name: "住所 (1 行目)" })).toHaveCount(0);
  return billing;
}

// Link の「情報を保存」を外す。Stripe の画面によっては、チェックボックス本体を押しても状態が変わらない
// （run 50947195915：aria-checked=true のまま「Clicking the checkbox did not change its state」）。
// そのときは横の文言（ラベル）を押して外す。どちらでも外れなければ、ここで分かるように失敗させる。
async function uncheckLinkSave(form: Frame, save: ReturnType<Frame["getByRole"]>) {
  if (!(await save.isChecked().catch(() => false))) return;
  await save.uncheck({ timeout: 5_000 }).catch(() => undefined);
  if (!(await save.isChecked().catch(() => false))) return;
  await form.getByText("次回以降のチェックアウトを迅速にするために情報を保存", { exact: true }).click({ timeout: 5_000 }).catch(() => undefined);
  await expect(save).not.toBeChecked({ timeout: 5_000 });
}

// テストモードの 3D セキュアの画面（入れ子の iframe）で「完了」を押す。
// 確認なしで通る（frictionless）こともあるので、Checkout から離れたらそのまま戻る。
async function completeTestThreeDSecure(page: Page) {
  await expect.poll(async () => {
    if (!page.url().startsWith("https://checkout.stripe.com/")) return "left";
    for (const frame of page.frames()) {
      const button = frame.getByRole("button", { name: /^(complete|complete authentication|完了|認証を完了)$/i });
      if (await button.count().catch(() => 0)) {
        await button.first().click().catch(() => undefined);
        return "completed";
      }
    }
    return "waiting";
  }, { timeout: 60_000, intervals: [1_000] }).not.toBe("waiting");
}
