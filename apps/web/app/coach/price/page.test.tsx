/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import type { CoachPrices } from "@/lib/coach-price";
import type { CoachOffers } from "@/lib/coach-offer";
import CoachPricePage from "./page";

// 価格の申請画面（本体 #1052 T1・T2・T3・T6）。
const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace, push: vi.fn() }) }));
const auth = vi.hoisted(() => ({ session: { user: { id: "coach" } } as unknown, token: "token" as string | null, loading: false }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/features", async (original) => ({ ...await original<typeof import("@/lib/features")>(), coachingEnabled: true }));
// 添削項目・見本動画の節（本体 #1086）のテストは、非表示フラグ（本体 #1234）を外した状態で従来どおり検証する。
// 非表示の出し分け自体は page.hidden.test.tsx で検証する。
vi.mock("@/lib/coach-offer", async (original) => ({ ...await original<typeof import("@/lib/coach-offer")>(), coachOfferExtrasHidden: false }));
// 見本動画の長さ読みは jsdom では実物が動かないため、プレミアム申込のテストと同じく差し替える（本体 #1109 T3）。
vi.mock("@/lib/review", async (original) => ({ ...await original<typeof import("@/lib/review")>(), videoDuration: async () => 10 }));
const apiFetch = vi.fn();
// 添削項目・見本動画の節（本体 #1086）の呼び出しは offersFetch に分け、価格のテストの呼び出し回数を変えない。
const offersFetch = vi.fn();
// 通貨の初期値のための国コード取得（本体 #1251、GET /v1/coach/me）も coachMeFetch に分け、価格のテストの呼び出し回数を変えない。
const coachMeFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => (String(args[0]) === "/v1/coach/me" ? coachMeFetch(...args) : String(args[0]).startsWith("/v1/coach/me/offers") || String(args[0]).startsWith("/v1/uploads") ? offersFetch(...args) : apiFetch(...args)),
}));

function prices(overrides: { standard?: Partial<CoachPrices["plans"][number]>; premium?: Partial<CoachPrices["plans"][number]> } = {}): CoachPrices {
  return {
    min_price_yen: 500,
    default_price_yen: 1000,
    plans: [
      { plan: "standard", price_yen: 1000, is_default: true, pending: null, approved: null, ...overrides.standard },
      { plan: "premium", price_yen: null, is_default: false, pending: null, approved: null, ...overrides.premium },
    ],
  };
}

function application(plan: "standard" | "premium", price: number, status: "pending" | "approved") {
  return { id: `${plan}-${price}`, plan, price_yen: price, source: "price" as const, status, created_at: "2026-11-26T00:00:00Z", updated_at: "2026-11-26T00:00:00Z", approved_at: status === "approved" ? "2026-11-26T01:00:00Z" : null, applied_at: null };
}

function offers(overrides: Partial<CoachOffers> = {}): CoachOffers {
  return { items: [], demo_videos: [], pending: null, approved: null, max_items: 5, max_item_chars: 30, max_demo_videos: 3, ...overrides };
}

function offerApplication(status: "pending" | "approved", items: string[], videos: { url: string; public_id: string }[] = []) {
  return { id: `offer-${status}`, items, demo_videos: videos, status, created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z", approved_at: status === "approved" ? "2026-11-27T01:00:00Z" : null, applied_at: null };
}

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  apiFetch.mockReset();
  offersFetch.mockReset();
  offersFetch.mockResolvedValue(offers());
  coachMeFetch.mockReset();
  coachMeFetch.mockResolvedValue({ application: { country_code: "JP" } });
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  setActiveLocale("ja");
});

function section(plan: "スタンダード" | "プレミアム" | "Standard" | "Premium") {
  return container.querySelector(`section[aria-label="${plan}"]`) as HTMLElement;
}

async function typeInto(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    setter.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

async function submit(form: HTMLFormElement) {
  await act(async () => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
}

it("プランごとにいまの価格と申請の状態を出し、500円未満は送らずに止める（T3）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").textContent).toContain("1,000円（共通の価格）");
  expect(section("スタンダード").textContent).toContain("動画1本への添削です。良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを、48時間以内に文章で返します。価格は1回分の金額です。");
  expect(section("プレミアム").textContent).toContain("未設定");
  expect(section("プレミアム").textContent).toContain("動画を合計6本まで、テーマ（スタートや練習内容など）ごとに分けて送ってもらいます。テーマごとに文章で回答し、最後に全体のまとめを返します。価格は6本分まとめての金額です。");
  expect(container.textContent).not.toContain("1回あたり");
  await typeInto(section("スタンダード").querySelector("input")!, "499");
  await submit(section("スタンダード").querySelector("form")!);
  expect(section("スタンダード").textContent).toContain("価格は500円以上で入力してください");
  expect(apiFetch).toHaveBeenCalledTimes(1);
});

it("申請すると承認待ちになり、金額の変更と取り下げができる（T1・T2）", async () => {
  apiFetch.mockResolvedValueOnce(prices());
  await act(async () => root.render(<CoachPricePage />));
  apiFetch.mockResolvedValueOnce(prices({ standard: { pending: application("standard", 2000, "pending") } }));
  await typeInto(section("スタンダード").querySelector("input")!, "2,000");
  await submit(section("スタンダード").querySelector("form")!);
  expect(apiFetch).toHaveBeenLastCalledWith("/v1/coach/me/prices/standard", { method: "PUT", token: "token", body: JSON.stringify({ price_yen: 2000 }) });
  expect(section("スタンダード").textContent).toContain("承認待ち2,000円");
  expect(section("スタンダード").textContent).toContain("申請を取り下げる");

  apiFetch.mockResolvedValueOnce(prices());
  const withdraw = [...section("スタンダード").querySelectorAll("button")].find((b) => b.textContent === "申請を取り下げる")!;
  await act(async () => withdraw.click());
  expect(apiFetch).toHaveBeenLastCalledWith("/v1/coach/me/prices/standard/withdraw", { method: "POST", token: "token" });
  expect(section("スタンダード").textContent).not.toContain("承認待ち");
  expect(section("スタンダード").textContent).toContain("申請を取り下げました");
});

it("承認済み・切り替え待ちの申請は取り下げられず、プレミアムは独立に出す（T2・T6）", async () => {
  apiFetch.mockResolvedValue(prices({ standard: { approved: application("standard", 3000, "approved") }, premium: { price_yen: 30000 } }));
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").textContent).toContain("切り替え待ち3,000円");
  expect(section("スタンダード").textContent).not.toContain("申請を取り下げる");
  expect(section("プレミアム").textContent).toContain("30,000円");
  expect(section("プレミアム").textContent).not.toContain("切り替え待ち");
});

it("英語表示では英語で出す（補足 S1）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue(prices({ standard: { pending: application("standard", 2000, "pending") } }));
  await act(async () => root.render(<CoachPricePage />));
  expect(container.textContent).toContain("Current price");
  expect(container.textContent).toContain("Awaiting approval");
  expect(container.textContent).toContain("Withdraw request");
  expect(section("Standard").textContent).toContain("One video review. You reply in writing within 48 hours: what is good, what to fix, recommended drills, and what you would do from tomorrow. The price is for one review.");
  expect(section("Premium").textContent).toContain("Up to 6 videos in total, sent in groups by theme (for example, starts or training sessions). You reply to each group in writing and finish with an overall summary. The price covers all 6 videos together.");
  expect(container.textContent).not.toContain("per request");
  expect(container.textContent).not.toMatch(/承認待ち|いまの価格/);
});

// 本体 #1086 W1：価格の画面に「添削項目・見本動画」の節があり、状態の表示・申請・上書き・取り下げができる。
function offerSection() {
  return container.querySelector('section[aria-label="添削項目・見本動画"]') as HTMLElement;
}

it("W1: 添削項目・見本動画の節に、いまの内容・承認待ち・切り替え待ちと、入力例を出す", async () => {
  apiFetch.mockResolvedValue(prices());
  offersFetch.mockResolvedValue(offers({
    items: ["接地の分析"],
    demo_videos: [{ url: "https://example.com/now.mp4", public_id: "track-talk-coaching/now" }],
    approved: offerApplication("approved", ["接地の分析", "腕振りの分析"]),
    pending: offerApplication("pending", ["スタート局面の詳しい分析"], [{ url: "https://example.com/p.mp4", public_id: "track-talk-coaching/p" }]),
  }));
  await act(async () => root.render(<CoachPricePage />));
  const sec = offerSection();
  expect(sec).not.toBeNull();
  expect(offersFetch).toHaveBeenCalledWith("/v1/coach/me/offers", { token: "token" });
  expect(sec.querySelector('[data-testid="offer-current"]')?.textContent).toContain("接地の分析");
  expect(sec.querySelector('[data-testid="offer-current"]')?.textContent).toContain("見本動画 1本");
  expect(sec.querySelector('[data-testid="offer-approved"]')?.textContent).toContain("腕振りの分析");
  expect(sec.querySelector('[data-testid="offer-pending"]')?.textContent).toContain("スタート局面の詳しい分析");
  // 固定の4項目は変更できない項目として出す。
  expect(sec.textContent).toContain("すべての回答に入る項目（変更できません）");
  for (const fixed of ["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"]) expect(sec.textContent).toContain(fixed);
  // 承認待ちがあれば、その内容が編集欄の初期値になる。入力例は運営者指定の文言（補足2 T2）。
  const inputs = [...sec.querySelectorAll<HTMLInputElement>('input[aria-label^="追加項目"]')];
  expect(inputs.map((i) => i.value)).toEqual(["スタート局面の詳しい分析"]);
  expect(inputs[0].placeholder).toBe("例：スタート局面の詳しい分析");
  expect(sec.textContent).not.toContain("コーチだったら明日から何をするか");
  expect(sec.querySelectorAll("video").length).toBeGreaterThan(0);
});

it("W1: 追加項目と見本動画のセットを申請し、承認待ちの上書き・取り下げができる", async () => {
  apiFetch.mockResolvedValue(prices());
  offersFetch.mockResolvedValueOnce(offers({ items: [], demo_videos: [] }));
  await act(async () => root.render(<CoachPricePage />));
  // 入力例は追加項目が0件でも見える。
  expect(offerSection().textContent).toContain("例：スタート局面の詳しい分析");
  const addButton = [...offerSection().querySelectorAll("button")].find((b) => b.textContent === "追加項目を足す")!;
  await act(async () => addButton.click());
  await typeInto(offerSection().querySelector<HTMLInputElement>('input[aria-label="追加項目 1"]')!, " スタート局面の詳しい分析 ");
  offersFetch.mockResolvedValueOnce(offers({ pending: offerApplication("pending", ["スタート局面の詳しい分析"]) }));
  await submit(offerSection().querySelector("form")!);
  expect(offersFetch).toHaveBeenLastCalledWith("/v1/coach/me/offers", { method: "PUT", token: "token", body: JSON.stringify({ items: ["スタート局面の詳しい分析"], demo_video_public_ids: [] }) });
  expect(offerSection().textContent).toContain("添削項目・見本動画を申請しました");
  expect(offerSection().querySelector('[data-testid="offer-pending"]')?.textContent).toContain("スタート局面の詳しい分析");

  // 上書き：項目を消して出し直す。
  const remove = [...offerSection().querySelectorAll("button")].find((b) => b.textContent === "削除")!;
  await act(async () => remove.click());
  offersFetch.mockResolvedValueOnce(offers({ pending: { ...offerApplication("pending", []), updated_at: "2026-11-27T02:00:00Z" } }));
  await submit(offerSection().querySelector("form")!);
  expect(offersFetch).toHaveBeenLastCalledWith("/v1/coach/me/offers", { method: "PUT", token: "token", body: JSON.stringify({ items: [], demo_video_public_ids: [] }) });
  expect(offerSection().textContent).toContain("申請の内容を変更しました");

  offersFetch.mockResolvedValueOnce(offers());
  const withdraw = [...offerSection().querySelectorAll("button")].find((b) => b.textContent === "申請を取り下げる")!;
  await act(async () => withdraw.click());
  expect(offersFetch).toHaveBeenLastCalledWith("/v1/coach/me/offers/withdraw", { method: "POST", token: "token" });
  expect(offerSection().textContent).toContain("申請を取り下げました");
  expect(offerSection().querySelector('[data-testid="offer-pending"]')).toBeNull();
});

it("W1: 固定項目と同じタイトル・31文字は送らずに止める", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  const addButton = () => [...offerSection().querySelectorAll("button")].find((b) => b.textContent === "追加項目を足す")!;
  await act(async () => addButton().click());
  await typeInto(offerSection().querySelector<HTMLInputElement>('input[aria-label="追加項目 1"]')!, "コーチだったら明日から何をするか");
  await submit(offerSection().querySelector("form")!);
  expect(offerSection().textContent).toContain("追加項目にはできません");
  await typeInto(offerSection().querySelector<HTMLInputElement>('input[aria-label="追加項目 1"]')!, "あ".repeat(31));
  await submit(offerSection().querySelector("form")!);
  expect(offerSection().textContent).toContain("30文字以内");
  expect(offersFetch).toHaveBeenCalledTimes(1);
});

it("小数（1500.5）は送信前に「金額を整数で入力してください」で止まる（本体 #1109 T2）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  await typeInto(section("スタンダード").querySelector("input")!, "1500.5");
  await submit(section("スタンダード").querySelector("form")!);
  expect(section("スタンダード").textContent).toContain("金額を整数で入力してください");
  expect(apiFetch).toHaveBeenCalledTimes(1);
});

it("見本動画に動画でないファイルを選ぶと「動画ファイルを選んでください」が出て取り込まれない（本体 #1109 T3）", async () => {
  apiFetch.mockResolvedValue(prices());
  offersFetch.mockResolvedValue(offers());
  await act(async () => root.render(<CoachPricePage />));
  const input = offerSection().querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [new File(["x"], "demo.png", { type: "image/png" })], configurable: true });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  await act(async () => { await Promise.resolve(); });
  expect(offerSection().textContent).toContain("動画ファイルを選んでください");
  expect(offerSection().textContent).not.toContain("demo.png");
  Object.defineProperty(input, "files", { value: [new File(["x"], "demo.mp4", { type: "video/mp4" })], configurable: true });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  // 動画の長さ読み（メタデータの成否イベント）は非同期なので、数回ゆだねてから確かめる。
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
  expect(offerSection().textContent).not.toContain("動画ファイルを選んでください");
  expect(offerSection().textContent).toContain("demo.mp4");
});
it("利用者を切り替えると、前のコーチの価格は新しい取得が終わるまで出さない（本体 #1108 T1）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").textContent).toContain("1,000円（共通の価格）");
  let resolveNext!: (value: CoachPrices) => void;
  const next = new Promise<CoachPrices>((res) => { resolveNext = res; });
  apiFetch.mockReset();
  apiFetch.mockReturnValue(next);
  auth.token = "token-b";
  auth.session = { user: { id: "coach-b" } };
  await act(async () => root.render(<CoachPricePage />));
  expect(container.textContent).not.toContain("1,000円（共通の価格）");
  await act(async () => { resolveNext(prices({ premium: { price_yen: 30000 } })); });
  expect(section("プレミアム").textContent).toContain("30,000円");
  auth.token = "token";
  auth.session = { user: { id: "coach" } };
});

it("履歴キャッシュから戻ったら（pageshow persisted）価格を取り直す（本体 #1108 T2）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").textContent).toContain("1,000円（共通の価格）");
  apiFetch.mockClear();
  apiFetch.mockResolvedValue(prices({ standard: { price_yen: 1500, is_default: false } }));
  const restored = new Event("pageshow");
  Object.defineProperty(restored, "persisted", { value: true });
  await act(async () => { window.dispatchEvent(restored); });
  await act(async () => { await Promise.resolve(); });
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coach/me/prices")).toBe(true);
  expect(section("スタンダード").textContent).toContain("1,500円");
});

// ---- 本体 #1251：外貨での入力（テスト項目6〜11）----
function currencySelect(plan: "スタンダード" | "プレミアム") {
  return section(plan).querySelector<HTMLSelectElement>('select[aria-label="通貨"]')!;
}

async function choose(select: HTMLSelectElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
  await act(async () => {
    setter.call(select, value);
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

it("通貨セレクタの初期値はコーチの国コードから決まり、取得はページで1回だけ（項目6）", async () => {
  coachMeFetch.mockResolvedValue({ application: { country_code: "US" } });
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(currencySelect("スタンダード").value).toBe("USD");
  expect(currencySelect("プレミアム").value).toBe("USD");
  expect([...currencySelect("スタンダード").options].map((o) => o.textContent)).toEqual(["円（JPY）", "ドル（USD）", "ポンド（GBP）", "カナダドル（CAD）", "オーストラリアドル（AUD）"]);
  expect(section("スタンダード").textContent).toContain("新しい価格を申請する（ドル）");
  expect(section("スタンダード").querySelector("input")!.getAttribute("inputmode")).toBe("decimal");
  expect(coachMeFetch).toHaveBeenCalledTimes(1);
  expect(coachMeFetch).toHaveBeenCalledWith("/v1/coach/me", { token: "token" });
});

it("国コードが JP なら JPY、取得失敗・application なしでも JPY（項目6）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(currencySelect("スタンダード").value).toBe("JPY");
  expect(section("スタンダード").textContent).toContain("新しい価格を申請する（円）");
  expect(section("スタンダード").querySelector("input")!.getAttribute("inputmode")).toBe("numeric");
  await act(async () => root.unmount());
  root = createRoot(container);
  coachMeFetch.mockRejectedValue(new Error("network"));
  await act(async () => root.render(<CoachPricePage />));
  expect(currencySelect("スタンダード").value).toBe("JPY");
  await act(async () => root.unmount());
  root = createRoot(container);
  coachMeFetch.mockResolvedValue({ application: null });
  await act(async () => root.render(<CoachPricePage />));
  expect(currencySelect("スタンダード").value).toBe("JPY");
});

it("USD で 20 と入れると ≒ 3,200円 とレート注記が出て、price_yen 3200 で送る（項目7）", async () => {
  coachMeFetch.mockResolvedValue({ application: { country_code: "US" } });
  apiFetch.mockResolvedValueOnce(prices());
  await act(async () => root.render(<CoachPricePage />));
  const preview = () => section("スタンダード").querySelector('[data-testid="price-preview-standard"]')!;
  expect(preview().textContent).toBe("換算レート ¥160 = $1（固定）");
  await typeInto(section("スタンダード").querySelector("input")!, "20");
  expect(preview().textContent).toContain("≒ 3,200円");
  expect(preview().textContent).toContain("換算レート ¥160 = $1（固定）");
  apiFetch.mockResolvedValueOnce(prices({ standard: { pending: application("standard", 3200, "pending") } }));
  await submit(section("スタンダード").querySelector("form")!);
  expect(apiFetch).toHaveBeenLastCalledWith("/v1/coach/me/prices/standard", { method: "PUT", token: "token", body: JSON.stringify({ price_yen: 3200 }) });
  expect(section("スタンダード").textContent).toContain("承認待ち3,200円");
});

it("JPY ではプレビューもレート注記も出ず、入力した円額をそのまま送る（項目8）", async () => {
  apiFetch.mockResolvedValueOnce(prices());
  await act(async () => root.render(<CoachPricePage />));
  await typeInto(section("スタンダード").querySelector("input")!, "1500");
  expect(section("スタンダード").querySelector('[data-testid="price-preview-standard"]')).toBeNull();
  expect(section("スタンダード").textContent).not.toContain("換算レート");
  apiFetch.mockResolvedValueOnce(prices());
  await submit(section("スタンダード").querySelector("form")!);
  expect(apiFetch).toHaveBeenLastCalledWith("/v1/coach/me/prices/standard", { method: "PUT", token: "token", body: JSON.stringify({ price_yen: 1500 }) });
});

it("換算後 500円未満（USD 3.12）は送らずに止め、読めない値は「正しく入力」で止める（項目9）", async () => {
  coachMeFetch.mockResolvedValue({ application: { country_code: "US" } });
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  await typeInto(section("スタンダード").querySelector("input")!, "3.12");
  expect(section("スタンダード").textContent).toContain("≒ 499円");
  await submit(section("スタンダード").querySelector("form")!);
  expect(section("スタンダード").textContent).toContain("価格は500円以上で入力してください");
  await typeInto(section("スタンダード").querySelector("input")!, "20.505");
  await submit(section("スタンダード").querySelector("form")!);
  expect(section("スタンダード").textContent).toContain("金額を正しく入力してください");
  expect(section("スタンダード").textContent).not.toContain("金額を整数で入力してください");
  expect(apiFetch).toHaveBeenCalledTimes(1);
});

it("承認待ちの円額は、初期通貨が外貨なら入力欄に入れず、JPY なら従来どおり入れる（項目10）", async () => {
  coachMeFetch.mockResolvedValue({ application: { country_code: "GB" } });
  apiFetch.mockResolvedValue(prices({ standard: { pending: application("standard", 8400, "pending") } }));
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").querySelector("input")!.value).toBe("");
  expect(section("スタンダード").textContent).toContain("承認待ち8,400円");
  expect(section("スタンダード").textContent).toContain("申請の金額を変更する（ポンド）");
  await act(async () => root.unmount());
  root = createRoot(container);
  coachMeFetch.mockResolvedValue({ application: { country_code: "JP" } });
  await act(async () => root.render(<CoachPricePage />));
  expect(section("スタンダード").querySelector("input")!.value).toBe("8400");
});

it("通貨を途中で切り替えると、入力はそのままでプレビューを再計算する（項目11）", async () => {
  coachMeFetch.mockResolvedValue({ application: { country_code: "US" } });
  apiFetch.mockResolvedValueOnce(prices());
  await act(async () => root.render(<CoachPricePage />));
  await typeInto(section("スタンダード").querySelector("input")!, "50");
  expect(section("スタンダード").textContent).toContain("≒ 8,000円");
  await choose(currencySelect("スタンダード"), "CAD");
  expect(section("スタンダード").querySelector("input")!.value).toBe("50");
  expect(section("スタンダード").textContent).toContain("≒ 5,750円");
  expect(section("スタンダード").textContent).toContain("換算レート ¥115 = C$1（固定）");
  await choose(currencySelect("スタンダード"), "AUD");
  expect(section("スタンダード").textContent).toContain("≒ 5,250円");
  await choose(currencySelect("スタンダード"), "JPY");
  expect(section("スタンダード").textContent).not.toContain("≒");
  expect(section("スタンダード").textContent).not.toContain("換算レート");
  // プレミアムの通貨は独立（スタンダードの切り替えに引きずられない）。
  expect(currencySelect("プレミアム").value).toBe("USD");
});

it("英語表示では通貨ラベル・レート注記も英語で出す（本体 #1251）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  coachMeFetch.mockResolvedValue({ application: { country_code: "US" } });
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(container.textContent).toContain("Request a new price (USD)");
  expect(container.textContent).toContain("Conversion rate ¥160 = $1 (fixed)");
  expect(container.textContent).toContain("US dollar (USD)");
  expect(container.textContent).not.toMatch(/換算レート|ドル/);
});

// 本体 #1551 T11：却下された申請。
function rejectedApplication(plan: "standard" | "premium", price: number, reason: string | null) {
  return { ...application(plan, price, "pending"), id: `${plan}-${price}-rejected`, status: "rejected" as const, rejected_at: "2026-12-10T00:00:00Z", rejection_reason: reason };
}

it("却下された申請は金額と理由を出し、そのまま申請し直せる。申請し直して承認待ちになると却下の表示は消える（本体 #1551 T11）", async () => {
  apiFetch.mockResolvedValueOnce(prices({ standard: { rejected: rejectedApplication("standard", 9000, "相場から大きく外れています") } }));
  await act(async () => root.render(<CoachPricePage />));
  const shown = container.querySelector('[data-testid="rejected-price-standard"]')!;
  expect(shown.textContent).toContain("前回の申請（9,000円）は却下されました");
  expect(shown.textContent).toContain("理由：相場から大きく外れています");
  expect(shown.textContent).toContain("新しい価格で申請し直すことができます");
  expect(container.querySelector('[data-testid="rejected-price-premium"]')).toBeNull();
  // 申請フォームは通常どおり（承認待ちがないので「申請する」）。
  expect(section("スタンダード").querySelector('button[type="submit"]')!.textContent).toBe("申請する");

  apiFetch.mockResolvedValueOnce(prices({
    standard: { pending: application("standard", 2000, "pending"), rejected: rejectedApplication("standard", 9000, "相場から大きく外れています") },
  }));
  await typeInto(section("スタンダード").querySelector("input")!, "2000");
  await submit(section("スタンダード").querySelector("form")!);
  expect(apiFetch).toHaveBeenLastCalledWith("/v1/coach/me/prices/standard", { method: "PUT", token: "token", body: JSON.stringify({ price_yen: 2000 }) });
  expect(container.querySelector('[data-testid="rejected-price-standard"]')).toBeNull();
  expect(section("スタンダード").textContent).toContain("承認待ち2,000円");
});

it("理由なしの却下は理由の行を出さず、切り替え待ちの表示と並べて出せる（本体 #1551 T11）", async () => {
  apiFetch.mockResolvedValue(prices({
    premium: { approved: application("premium", 30000, "approved"), rejected: rejectedApplication("premium", 50000, null) },
  }));
  await act(async () => root.render(<CoachPricePage />));
  const shown = container.querySelector('[data-testid="rejected-price-premium"]')!;
  expect(shown.textContent).toContain("前回の申請（50,000円）は却下されました");
  expect(shown.textContent).not.toContain("理由：");
  expect(section("プレミアム").textContent).toContain("切り替え待ち30,000円");
});

it("英語表示では却下の表示も英語で出す（本体 #1551）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue(prices({ standard: { rejected: rejectedApplication("standard", 9000, "too high") } }));
  await act(async () => root.render(<CoachPricePage />));
  const shown = container.querySelector('[data-testid="rejected-price-standard"]')!;
  expect(shown.textContent).toContain("was declined");
  expect(shown.textContent).toContain("Reason: too high");
  expect(shown.textContent).not.toMatch(/[ぁ-んァ-ン]/);
});
