/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { ReferralGuideView } from "./page-view";
import { metadata } from "./page";

// 本体 #823 の説明ページの描画テスト。未ログイン前提の静的ページとして固定する。
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

const JA_TEXTS = [
  "2人に紹介すると2,000円分無料！",
  "紹介の流れ",
  "購入すると、あなたの紹介IDが発行されます",
  "購入完了の画面とマイページに、あなたの紹介ID（6文字）が表示されます。",
  "紹介IDを友達に伝える",
  "マイページで、紹介IDをコピーしたり共有ボタンで送ったりできます。",
  "友達がコーチを選んで、申し込みに進む",
  "友達は、スタンダードかプレミアムの購入で申し込めます。",
  "友達が、購入の手続きで紹介IDを入力して購入を完了する",
  "「紹介ID」の欄に、受け取ったIDを入力します。入力しないと、紹介として数えられません。購入が完了すると、紹介してくれた方に「1人分」として数えられます。",
  "友達2人が購入すると、¥1,000クーポン2枚（合計2,000円分）をプレゼント",
  "あと何人かは、マイページで確認できます。クーポンは3,000円以上の申込みで使うと、お支払いの額から1,000円差し引かれます（1回の申込に1枚まで）。",
  "注意点",
  "紹介IDを使って購入すると、この購入ではあなたの紹介IDは発行されません。",
  "紹介IDの入力は任意です。空欄でも購入できます。",
  "使えない紹介IDを入力しても、購入は止まりません（紹介として数えられないだけです）。",
  "自分の紹介IDは、自分の購入には使えません。",
  "同じ友達は、同じ紹介者には1回だけ数えられます。",
  "対象はスタンダードの都度払いと、プレミアムの定価でのカード購入です。クーポンを使った申込みと追加質問は対象外です。",
  "クーポンを使って申し込んだ分は、紹介の人数には数えません。",
  "¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。",
  "1回の申込みに使えるクーポンは1枚までです。チケットとは一緒に使えません。",
  "¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。",
  "コーチ一覧へ",
];

it("日本語で見出し・全ステップ・注意書き・末尾リンクを表示し、導入文は表示しない", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const text = container.textContent ?? "";
  for (const expected of JA_TEXTS) expect(text).toContain(expected);
  expect(container.querySelector("h1")?.textContent).toBe("2人に紹介すると2,000円分無料！");
  expect(text).not.toContain("友達2人に紹介すると、1回無料！");
  expect(text).not.toContain("購入すると、紹介IDが発行されます。そのIDで友達2人が購入すると、紹介してくれた方に無料チケットがプレゼントされます。");
  expect(text).not.toContain("無料チケットは動画添削1回分です。有効期限は、プレゼントされてから6か月です。");
  const stepTitles = [...container.querySelectorAll("ol > li")].map((li) => li.textContent ?? "");
  expect(stepTitles).toHaveLength(5);
  expect(stepTitles[0]).toContain("購入すると、あなたの紹介IDが発行されます");
  expect(stepTitles[1]).toContain("紹介IDを友達に伝える");
  expect(stepTitles[2]).toContain("友達がコーチを選んで、申し込みに進む");
  expect(stepTitles[3]).toContain("友達が、購入の手続きで紹介IDを入力して購入を完了する");
  expect(stepTitles[4]).toContain("友達2人が購入すると、¥1,000クーポン2枚（合計2,000円分）をプレゼント");
  expect(container.querySelector('a[href="/me"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching"]')).not.toBeNull();
  expect(text).not.toContain("紹介IDを使わずに購入すると、あなたの紹介IDが発行されます");
  expect(text).not.toContain("知っておいてほしいこと");
  expect(text).not.toContain("あなたの紹介IDと進捗を見る");
  const noteItems = [...container.querySelectorAll("ul > li")].map((li) => li.textContent ?? "");
  expect(noteItems).toHaveLength(10);
  expect(noteItems[0]).toBe("紹介IDを使って購入すると、この購入ではあなたの紹介IDは発行されません。");
  expect(noteItems.slice(1)).toEqual([
    "紹介IDの入力は任意です。空欄でも購入できます。",
    "使えない紹介IDを入力しても、購入は止まりません（紹介として数えられないだけです）。",
    "自分の紹介IDは、自分の購入には使えません。",
    "同じ友達は、同じ紹介者には1回だけ数えられます。",
    "対象はスタンダードの都度払いと、プレミアムの定価でのカード購入です。クーポンを使った申込みと追加質問は対象外です。",
  "クーポンを使って申し込んだ分は、紹介の人数には数えません。",
    "¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。",
    "1回の申込みに使えるクーポンは1枚までです。チケットとは一緒に使えません。",
  "¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。",
  ]);
});

it("ステップ2の本文は共有ボタンにも触れ、旧本文は出さない（本体 #996 S10）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const second = container.querySelectorAll("ol > li")[1];
  expect(second?.textContent).toContain("紹介IDを友達に伝える");
  expect(second?.textContent).toContain("マイページで、紹介IDをコピーしたり共有ボタンで送ったりできます。");
  expect(container.textContent).not.toContain("マイページで紹介IDをコピーできます。");
});

it("ステップ4に紹介ID見本を表示せず、実際の input 要素もない", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const text = container.textContent ?? "";
  expect(text).toContain("紹介ID");
  expect(text).not.toContain("K7M3QX");
  const fourth = container.querySelectorAll("ol > li")[3];
  expect(fourth?.textContent).toContain("友達が、購入の手続きで紹介IDを入力して購入を完了する");
  expect(fourth?.textContent).toContain("「紹介ID」の欄に、受け取ったIDを入力します。");
  expect(container.querySelector("input")).toBeNull();
});

it("英語表示では固定の英訳が出て、新規文の日本語が残らない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReferralGuideView />));
  const text = container.textContent ?? "";
  expect(text).toContain("How it works");
  expect(container.querySelector("h1")?.textContent).toBe("Refer 2 friends, get ¥2,000 off!");
  expect(text).not.toContain("Refer two friends and get one free review (¥1,000)!");
  expect(text).not.toMatch(/free ticket/i);
  expect(text).not.toContain("Refer two friends and get a free review!");
  expect(text).not.toContain("A referral code is issued when you make a purchase. When two friends purchase using that code, the person who referred them receives a free ticket.");
  expect(text).not.toContain("The free ticket is good for one video review and expires 6 months after it is granted.");
  expect(text).toContain("Your friend types the code into the “Referral code” field. If they skip it, the purchase will not count as a referral. Once the purchase is complete, it counts as one referral for the person who shared the code.");
  expect(text).toContain("Your 6-character referral code appears on the purchase completion screen and on your My Page.");
  expect(text).toContain("Your friend chooses a coach and starts a request");
  expect(text).toContain("Your referral code is issued when you make a purchase");
  expect(text).toContain("Please note");
  expect(text).toContain("If you purchase with a referral code, this purchase will not issue your own referral code.");
  expect(text).toContain("Browse coaches");
  expect(text).not.toContain("Purchase without a referral code to get your own code");
  expect(text).not.toContain("Good to know");
  expect(text).not.toContain("See your referral code and progress");
  for (const ja of JA_TEXTS.slice(1)) expect(text).not.toContain(ja);
});

it("ステップ5のクーポン説明は価格に依らない一般形で、旧例示とプラン限定の言い方が残らない（本体 #1060）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const fifth = container.querySelectorAll("ol > li")[4]?.textContent ?? "";
  expect(fifth).toContain("あと何人かは、マイページで確認できます。クーポンは3,000円以上の申込みで使うと、お支払いの額から1,000円差し引かれます（1回の申込に1枚まで）。");
  expect(container.textContent).not.toContain("1,000円の申込みなら");
  expect(fifth).not.toContain("スタンダードの申込みで使");
  expect(fifth).not.toContain("プレミアム");

  await act(async () => root.unmount());
  root = createRoot(container);
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReferralGuideView />));
  const fifthEn = container.querySelectorAll("ol > li")[4]?.textContent ?? "";
  expect(fifthEn).toContain("You can check how many more are needed on My Page. When you use a coupon on a request of ¥3,000 or more, ¥1,000 is deducted from the amount you pay (one coupon per request).");
  expect(container.textContent).not.toContain("¥1,000 request");
  expect(fifthEn).not.toMatch(/Standard request/);
  expect(fifthEn).not.toMatch(/[ぁ-んァ-ン]/);
});

it("英訳辞書は新キーだけを持ち、旧キーは無い（本体 #1060）", () => {
  expect(en["あと何人かは、マイページで確認できます。クーポンは3,000円以上の申込みで使うと、お支払いの額から1,000円差し引かれます（1回の申込に1枚まで）。"]).toBe(
    "You can check how many more are needed on My Page. When you use a coupon on a request of ¥3,000 or more, ¥1,000 is deducted from the amount you pay (one coupon per request).",
  );
  expect(Object.keys(en).some((k) => k.includes("1,000円の申込みなら"))).toBe(false);
});

const STEP3_BODY = "友達は、スタンダードかプレミアムの購入で申し込めます。";
const STEP3_BODY_OLD = "友達は、スタンダードの都度払いか、プレミアムの定価でのカード購入で申し込みます。";
const STEP3_BODY_EN = "Your friend can sign up by purchasing Standard or Premium.";
const STEP3_BODY_EN_OLD = "Your friends sign up with a pay-per-request Standard purchase or a full-price Premium card purchase.";

it("ステップ3の本文は新文で、旧文は出ない（本体 #1460 T1・T2）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const text = container.textContent ?? "";
  expect(text).toContain(STEP3_BODY);
  expect(text).not.toContain(STEP3_BODY_OLD);
  const third = container.querySelectorAll("ol > li")[2]?.textContent ?? "";
  expect(third).toContain("友達がコーチを選んで、申し込みに進む");
  expect(third).toContain(STEP3_BODY);
});

it("英語表示ではステップ3の新英訳が出て、旧英訳と日本語は出ない（本体 #1460 T3）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReferralGuideView />));
  const text = container.textContent ?? "";
  expect(text).toContain(STEP3_BODY_EN);
  expect(text).not.toContain(STEP3_BODY_EN_OLD);
  expect(text).not.toContain(STEP3_BODY);
});

it("英訳辞書はステップ3の新キーだけを持ち、旧キーは無い（本体 #1460 T4）", () => {
  expect(en[STEP3_BODY]).toBe(STEP3_BODY_EN);
  expect(Object.prototype.hasOwnProperty.call(en, STEP3_BODY_OLD)).toBe(false);
});

// 本体 #1601 T-A3：メタデータ description に3,000円条件と有効期限6か月を含める。
it("#1601 T-A3: メタデータ description にクーポンの3,000円条件と有効期限6か月が含まれる", () => {
  expect(metadata.description).toContain("クーポンは3,000円以上の申込みで使えます");
  expect(metadata.description).toContain("有効期限は、プレゼントされてから6か月です");
});

// 本体 #1612 T3・T4：バナーから移した条件文を、タイトル直下・紹介の流れの前に表示する。
const CONDITIONS_JA = "3,000円以上の申込みで使える¥1,000クーポン2枚・有効期限6か月・本人のみ・1回の申込に1枚まで";
const CONDITIONS_EN = "Two ¥1,000 coupons for requests of ¥3,000 or more · valid for 6 months · recipient only · one per request";

it("#1612 T3: 条件文をタイトル直下・紹介の流れの前に表示する（JA）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralGuideView />));
  const h1 = container.querySelector("h1");
  const conditions = [...container.querySelectorAll("p")].find((el) => el.textContent === CONDITIONS_JA);
  const flow = [...container.querySelectorAll("h2")].find((el) => el.textContent === "紹介の流れ");
  expect(conditions).toBeDefined();
  expect(h1?.compareDocumentPosition(conditions!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(conditions!.compareDocumentPosition(flow!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

it("#1612 T4: 条件文の英訳をタイトル直下・紹介の流れの前に表示し、日本語は残らない（EN）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReferralGuideView />));
  const h1 = container.querySelector("h1");
  const conditions = [...container.querySelectorAll("p")].find((el) => el.textContent === CONDITIONS_EN);
  const flow = [...container.querySelectorAll("h2")].find((el) => el.textContent === "How it works");
  expect(conditions).toBeDefined();
  expect(h1?.compareDocumentPosition(conditions!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(conditions!.compareDocumentPosition(flow!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(container.textContent).not.toContain(CONDITIONS_JA);
  expect(en[CONDITIONS_JA]).toBe(CONDITIONS_EN);
});
