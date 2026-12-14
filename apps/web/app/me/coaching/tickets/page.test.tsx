/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { TicketSummary } from "@/lib/coaching-tickets";
import Page from "./page";

// クーポンの画面（本体 #1267）。チケットは廃止済み（本体 #1031）で、この画面は ¥2,000 クーポン（#1453）の保有状況を見るだけで、
// チケットの残高・購入履歴・販売終了文は出さず、購入の導線も置かない。
const mocks = vi.hoisted(() => ({ api: vi.fn(), router: { replace: vi.fn() }, query: "" }));
vi.mock("next/navigation", () => ({ useRouter: () => mocks.router, useSearchParams: () => new URLSearchParams(mocks.query) }));
vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: ReactNode }) => <a href={href}>{children}</a> }));
const auth = vi.hoisted(() => ({ token: "test" as string | null, session: { user: { id: "athlete" } } as { user: { id: string } } | null, loading: false }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
const initial: TicketSummary = {
  balance: { available: 0, reserved: 0 }, products: [],
  purchases: [], ledger: [], can_purchase: false, sales_open: false,
  purchase_block_reason: "チケットの販売は終了しました。発行済みのチケットは有効期限まで利用できます。スタンダード・追加質問は申込み時にカードでお支払いください",
  unit_yen: 1000, single_price_yen: 1000, review_units: 1, validity_months: 6, is_minor: false, next_expiry: null,
  coupons: { available: 0, next_expires_at: null, amount_yen: 2000, terms: "" },
};
let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset(); mocks.router.replace.mockReset(); mocks.query = ""; sessionStorage.clear();
  auth.token = "test"; auth.session = { user: { id: "athlete" } };
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });
async function render() { await act(async () => root.render(<Page />)); }
const buttons = () => [...container.querySelectorAll("button")].map((b) => b.textContent ?? "");
const summaryResponse = (summary: TicketSummary) => (path: string) => Promise.resolve(path === "/v1/me/coaching/tickets" ? summary : { referral: null });

const withCoupons = (available: number, next_expires_at: string | null = "2027-05-14T09:00:00Z"): TicketSummary => ({
  ...initial, coupons: { available, next_expires_at: available > 0 ? next_expires_at : null, amount_yen: 2000, terms: "" },
});

it("見出しは「クーポン」、再読み込みボタンは「クーポン情報を再読み込み」で、チケットの表記は出さない（本体 #1267 テスト9）", async () => {
  mocks.api.mockImplementation(summaryResponse(initial));
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("クーポン");
  expect(buttons()).toContain("クーポン情報を再読み込み");
  expect(container.textContent).not.toContain("チケット・クーポン");
  expect(container.textContent).not.toContain("チケット情報を再読み込み");
});

it("チケットの残高・購入履歴・販売終了文は、データがあっても出さない（本体 #1267 テスト10）", async () => {
  mocks.api.mockImplementation(summaryResponse({
    ...initial, balance: { available: 3, reserved: 0 },
    next_expiry: { expires_at: "2027-05-01T00:00:00Z", available: 3 },
    purchases: [{
      id: "p1", request_key: "k1", quantity: 5, amount_yen: 5000, status: "paid", available: 3, reserved: 0, refunded_yen: 0,
      consumed: 2, expired: 0, expires_at: "2027-05-01T00:00:00Z", created_at: "2026-11-01T00:00:00Z",
    }],
  }));
  await render();
  expect(container.textContent).not.toContain("チケットの残り");
  expect(container.textContent).not.toContain("購入したチケット");
  expect(container.textContent).not.toContain("チケットの販売は終了しました");
  expect(container.textContent).not.toContain("未使用 3枚");
});

it("¥2,000 クーポンの枚数といちばん早い有効期限を出し、使う入口へ案内する。注意文はチケットに触れない（本体 #1267 テスト11）", async () => {
  mocks.api.mockImplementation(summaryResponse(withCoupons(2)));
  await render();
  const section = container.querySelector('section[aria-label="クーポンの残り"]');
  expect(section?.textContent).toContain("¥2,000クーポンの残り 2枚");
  expect(section?.textContent).toContain("いちばん早い有効期限：");
  expect(section?.textContent).toContain("¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。");
  expect(section?.textContent).toContain("¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。");
  expect(section?.textContent).not.toContain("チケットとは一緒に使えません");
  expect(section?.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチを選んでクーポンを使う");
});

it("英語表示でもクーポン額面は円で出す（本体 #1292 のドル換算を #1435 後半で置き換え）", async () => {
  const { en } = await import("@/lib/i18n-en");
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  try {
    mocks.api.mockImplementation(summaryResponse(withCoupons(2)));
    await render();
    expect(container.textContent).toContain("¥2,000 coupons left: 2");
    expect(container.textContent).not.toContain("$3.13");
  } finally {
    setActiveLocale("ja");
  }
});

it("クーポンが0枚なら有効期限は出さず、紹介の説明ページへ案内する（本体 #1267 テスト11）", async () => {
  mocks.api.mockImplementation(summaryResponse(initial));
  await render();
  const section = container.querySelector('section[aria-label="クーポンの残り"]');
  expect(section?.textContent).toContain("¥2,000クーポンの残り 0枚");
  expect(section?.textContent).not.toContain("いちばん早い有効期限");
  expect(section?.textContent).toContain("¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。");
  expect(section?.textContent).toContain("¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。");
  expect(section?.querySelector('a[href="/referral"]')?.textContent).toBe("紹介でクーポンをもらう方法");
});

it("購入の入口は無く、POST も飛ばない（本体 #1031 S3・#1267 テスト14）", async () => {
  mocks.api.mockImplementation(summaryResponse(initial));
  await render();
  expect(buttons().some((b) => b.includes("購入"))).toBe(false);
  expect(container.textContent).not.toContain("5,000");
  expect(mocks.api.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
});

// 本体 #1108：要約は利用者と組で持ち、切り替え・履歴復帰で前の利用者の分を出さない（#1267 でクーポン枚数で確かめる）。
it("利用者を切り替えると、前の利用者のクーポン枚数は新しい取得が終わるまで出さない（本体 #1108 T1・#1267 テスト12）", async () => {
  mocks.api.mockImplementation(summaryResponse(withCoupons(3)));
  await render();
  expect(container.textContent).toContain("¥2,000クーポンの残り 3枚");
  let resolveNext!: (value: TicketSummary) => void;
  const next = new Promise<TicketSummary>((res) => { resolveNext = res; });
  mocks.api.mockImplementation((path: string) => (path === "/v1/me/coaching/tickets" ? next : Promise.resolve({ referral: null })));
  auth.token = "test-b"; auth.session = { user: { id: "athlete-b" } };
  await render();
  expect(container.textContent).not.toContain("¥2,000クーポンの残り 3枚");
  await act(async () => { resolveNext(withCoupons(5)); });
  expect(container.textContent).toContain("¥2,000クーポンの残り 5枚");
});

it("履歴キャッシュから戻ったら（pageshow persisted）取り直し、persisted でなければ取り直さない（本体 #1108 T2・#1267 テスト13）", async () => {
  mocks.api.mockImplementation(summaryResponse(withCoupons(3)));
  await render();
  expect(container.textContent).toContain("¥2,000クーポンの残り 3枚");
  mocks.api.mockClear();
  mocks.api.mockImplementation(summaryResponse(withCoupons(4)));
  const restored = new Event("pageshow");
  Object.defineProperty(restored, "persisted", { value: true });
  await act(async () => { window.dispatchEvent(restored); });
  await act(async () => { await Promise.resolve(); });
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/me/coaching/tickets")).toBe(true);
  expect(container.textContent).toContain("¥2,000クーポンの残り 4枚");
  mocks.api.mockClear();
  const plain = new Event("pageshow");
  Object.defineProperty(plain, "persisted", { value: false });
  await act(async () => { window.dispatchEvent(plain); });
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/me/coaching/tickets")).toBe(false);
});
