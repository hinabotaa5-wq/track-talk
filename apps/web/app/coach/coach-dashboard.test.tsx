/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CoachDashboard } from "./coach-dashboard";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { ApiRequestError } from "@/lib/api";

const apiFetch = vi.fn();
const flags = vi.hoisted(() => ({ enabled: true, locale: undefined as string | undefined }));
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  get coachingEnabled() {
    return flags.enabled;
  },
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: {}, profile: { locale: flags.locale }, token: "test", loading: false }),
}));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: vi.fn() }) }));
// 表示言語は LocaleProvider が決める。ここでは利用者の言語（flags.locale）をそのまま使う。
vi.mock("@/components/locale-provider", () => ({ useLocale: () => (flags.locale === "en" ? "en" : "ja") }));
const linkPrefetch = vi.hoisted(() => new Map<string, unknown>());
vi.mock("next/link", () => ({
  default: ({ href, children, prefetch, onNavigate: _onNavigate, ...props }: { href: string; children: ReactNode; prefetch?: unknown; onNavigate?: unknown }) => {
    void _onNavigate;
    linkPrefetch.set(href, prefetch);
    return <a href={href} {...props}>{children}</a>;
  },
  useLinkStatus: () => ({ pending: false }),
}));

const application = {
  name: "テストコーチ",
  service_types: ["video_review"],
  tier: "coach",
  events: ["100m"],
  status: "approved",
  applied_at: "2026-01-01T00:00:00Z",
  reviewed_at: null,
  on_duty: true,
  daily_cap: 5,
  photo_url: "",
  pledged: true,
  payouts_ready: false,
};

function reviewRequest(id: string) {
  return {
    id,
    event: "100m",
    tier: "coach",
    question: "フォームを見てください",
    focus: [],
    status: "in_review",
    due_at: "2026-12-01T00:00:00Z",
    requested_coach_id: "coach-1",
    coach_reward_yen: 1050,
  };
}

function mockAll(overrides: Record<string, unknown> = {}) {
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") {
      return Promise.resolve({ application, rating: { count: 3, average: 4.5, paused: false } });
    }
    if (path === "/v1/coach/requests") {
      return Promise.resolve({
        offers: [
          { id: "o1", expires_at: new Date(Date.now() + 50 * 60000).toISOString(), request: reviewRequest("r0") },
          { id: "o2", expires_at: new Date(Date.now() + 80 * 60000).toISOString(), request: reviewRequest("r0b") },
        ],
        reviewing: [reviewRequest("r1")],
      });
    }
    if (path === "/v1/coach/consultations") return Promise.resolve({ consultations: [{ id: "c1" }] });
    if (path === "/v1/coach/contracts") {
      return Promise.resolve({ contracts: [{ id: "k1", status: "applied" }, { id: "k2", status: "active" }] });
    }
    if (path === "/v1/coach/me/earnings") {
      return Promise.resolve({ unpaid_yen: 1050, next_payout_date: "2026-12-15", next_payout_yen: 1050 });
    }
    if (path === "/v1/coach/me/identity-status") return Promise.resolve({ registered: false, applies: true });
    if (path in overrides) return Promise.resolve(overrides[path]);
    return Promise.reject(new Error(`unexpected ${path}`));
  });
}

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  flags.enabled = true;
  flags.locale = undefined;
  setActiveLocale("ja");
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

function tileLinks() {
  return [...container.querySelectorAll("nav.grid a")];
}

function tileHrefs() {
  return tileLinks().map((a) => a.getAttribute("href"));
}

function tileLabels() {
  return tileLinks().map((a) => a.getAttribute("aria-label"));
}

it.each([
  ["suspended", true],
  ["ended", true],
  ["withdrawn", true],
  ["pending", false],
  ["rejected", false],
])("shows the non-approved coach payout link for %s only when applicable", async (status, visible) => {
  apiFetch.mockResolvedValue({ application: { ...application, status } });
  await act(async () => root.render(<CoachDashboard />));
  const link = container.querySelector('a[href="/coach/payouts"]');
  if (visible) {
    expect(link?.textContent).toBe("報酬・口座");
  } else {
    expect(link).toBeNull();
  }
  if (status === "withdrawn") expect(container.querySelector("input")).not.toBeNull();
  if (status === "suspended") expect(container.textContent).toContain("コーチの活動を停止しています。");
  if (status === "ended") expect(container.textContent).toContain("コーチの登録は終了しました。");
});

// 取得はマウント時に走るので、条件を変える時は掛け直す。
async function renderFresh() {
  await act(async () => root.unmount());
  container.remove();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  await act(async () => root.render(<CoachDashboard />));
}

it("ランチャーは7タイルの入口だけで（カレンダーは廃止）、中身のセクションを出さない（#1052 T9）", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  expect(tileHrefs()).toEqual([
    "/coach/reviewing",
    "/coach/price",
    "/coach/payouts",
    "/coach/profile",
    "/me/push",
    "/coach/feedback",
    "/coach/history",
  ]);
  // 中身は個別画面に切り出したので、ランチャーには出さない。
  expect(container.textContent).not.toContain("引き受ける");
  expect(container.textContent).not.toContain("見送る");
  expect(container.textContent).not.toContain("対応待ちの追加相談");
  expect(container.textContent).not.toContain("受け取り口座を登録する");
  expect(container.querySelector('a[href="/me/coaching"]')).toBeNull();
  // 本体 #1007 B5・B11：継続プランは休眠。届いた相談・継続プランのタイルは出さない。
  // 本体 #1593：身元情報タイルは海外コーチのみ（この国内コーチには出ない）。
  for (const href of ["/coach/plans", "/coach/support-consults", "/coach/commerce"]) expect(container.querySelector(`a[href="${href}"]`)).toBeNull();
  // 本体 #1052 T9：追加相談・契約・申込みのタイルは出さず、件数も取りに行かない（各ルートは残す）。
  for (const href of ["/coach/consultations", "/coach/contracts"]) expect(container.querySelector(`a[href="${href}"]`)).toBeNull();
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coach/consultations" || path === "/v1/coach/contracts")).toBe(false);
  // 価格タイルは価格の申請画面へ遷移する。
  const price = tileLinks().find((a) => a.getAttribute("href") === "/coach/price");
  expect(price?.getAttribute("aria-label")).toBe("価格");
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coach/me/identity-status")).toBe(false);
  // ステータスバーは従来どおり操作できる。
  expect(container.querySelector('[role="switch"][aria-label="受付中"]')?.getAttribute("aria-checked")).toBe("true");
  expect(container.querySelector("select")).toBeNull();
  // 星評価は廃止：API が評価を返しても平均・件数は出さない。
  expect(container.textContent).not.toContain("★4.5（3件）");
  expect(container.textContent).not.toContain("★");
  // フッターは要約1行とやめる導線だけ。
  expect(container.textContent).toContain("未払い1,050円");
  expect(container.querySelector('a[href="/coach/withdraw"]')).not.toBeNull();
});

// #2102：タイル先は動的画面なので、全体を先読みし、タップ直後から読み込み表示を出す入口にする。
it("タイルは全部、全体の先読みと読み込み表示付きで遷移する（#2102）", async () => {
  mockAll();
  linkPrefetch.clear();
  await act(async () => root.render(<CoachDashboard />));
  expect(tileHrefs()).toHaveLength(7);
  for (const href of tileHrefs()) {
    expect(linkPrefetch.get(href!)).toBe(true);
  }
  for (const tile of tileLinks()) {
    expect(tile.hasAttribute("data-screen-loader")).toBe(true);
    expect(tile.hasAttribute("data-pending-link")).toBe(true);
  }
});

it("paused が true でも停止注記は出ない（評価制度は廃止）", async () => {
  mockAll({ "/v1/coach/me": { application, rating: { count: 8, average: 2.1, paused: true } } });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("依頼が回ってきません");
  expect(container.querySelector('[role="switch"][aria-label="受付中"]')?.getAttribute("aria-checked")).toBe("true");
});

it("バッジは実件数と一致し、口座未登録の点は条件の時だけ出す", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  expect(tileLabels()).toContain("対応中（1件）");
  expect(tileLabels()).toContain("報酬・口座（要確認）");
  expect(container.querySelector('a[href="/coach/payouts"] span.bg-amber-400')).not.toBeNull();
  // 身元情報タイルは国内コーチには出さない（本体 #1593）。
  expect(tileLabels().some((label) => label?.startsWith("身元情報"))).toBe(false);

  // 海外コーチでも payouts_ready が true なら報酬タイルに注意の点を出さない（#1365 T7）。
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application: { ...application, country_code: "US", payouts_ready: true } });
    if (path === "/v1/coach/requests") return Promise.resolve({ offers: [], reviewing: [] });
    if (path === "/v1/coach/consultations") return Promise.resolve({ consultations: [] });
    if (path === "/v1/coach/contracts") return Promise.resolve({ contracts: [] });
    if (path === "/v1/coach/me/earnings") return Promise.resolve({ unpaid_yen: 0 });
    return Promise.reject(new Error(`unexpected ${path}`));
  });
  await renderFresh();
  expect(container.querySelector('a[href="/coach/payouts"]')?.getAttribute("aria-label")).toBe("報酬・口座");
  expect(container.querySelector('a[href="/coach/payouts"] span.bg-amber-400')).toBeNull();
  // 本体 #1593：海外コーチには身元情報タイルを出す。
  const identity = tileLinks().find((a) => a.getAttribute("href") === "/coach/commerce");
  expect(identity?.getAttribute("aria-label")).toBe("身元情報");

  // 取得失敗でも入口は壊れない。
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application });
    return Promise.reject(new Error("down"));
  });
  await renderFresh();
  expect(tileHrefs()).toHaveLength(7);
});

// 本体 #1202：コーチ登録は招待コードだけ。未承認のコーチ画面そのものを招待コードの入力画面にする。
const inviteInput = () => container.querySelector<HTMLInputElement>('input[aria-label="招待コード"]');
const inviteButton = () => [...container.querySelectorAll("button")].find((b) => b.textContent === "招待コードで登録する");

it("未承認（応募なし）では招待コードの入力欄と招待制の文言を出し、応募ボタンは出さない（#1202 T1）", async () => {
  apiFetch.mockResolvedValue({ application: null });
  await act(async () => root.render(<CoachDashboard />));
  expect(inviteInput()).not.toBeNull();
  expect(inviteButton()).toBeDefined();
  expect(container.textContent).toContain("コーチの登録は招待制です。運営から招待コードを受け取った方は、下の欄に入力してください。");
  expect(container.textContent).not.toContain("コーチを募集しています");
  expect(container.textContent).not.toContain("コーチに応募する");
  expect(container.querySelector('a[href="/coach/apply"]')).toBeNull();
  expect(container.textContent).not.toContain("コーチングは準備中です");
  expect(container.querySelector('nav[aria-label="コーチのメニュー"]')).toBeNull();
});

it("非コーチにはコーチ専用の依頼・収益・価格を取得しない", async () => {
  apiFetch.mockResolvedValue({ application: null });
  await act(async () => root.render(<CoachDashboard />));

  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coach/me"]);
  for (const path of ["/v1/coach/requests", "/v1/coach/me/earnings", "/v1/coach/me/prices"]) {
    expect(apiFetch).not.toHaveBeenCalledWith(path, expect.anything());
  }
});

it.each(["pending", "rejected", "withdrawn"])("未承認（%s）では招待フォームと「応募内容を確認」リンクを出す（#1202 T2）", async (status) => {
  apiFetch.mockResolvedValue({ application: { ...application, status } });
  await act(async () => root.render(<CoachDashboard />));
  expect(inviteInput()).not.toBeNull();
  expect(container.querySelector('a[href="/coach/apply"]')?.textContent).toBe("登録状況・登録内容を確認する");
  expect(container.textContent).not.toContain("コーチに応募する");
});

it.each([
  ["suspended", "コーチの活動を停止しています。詳しくはお問い合わせください。"],
  ["ended", "コーチの登録は終了しました。残りの報酬は次の支払日にお支払いします。詳しくはお問い合わせください。"],
])("%s では招待フォームも応募ボタンも出さず、状態の文言を出す（#1202 T3）", async (status, note) => {
  apiFetch.mockResolvedValue({ application: { ...application, status } });
  await act(async () => root.render(<CoachDashboard />));
  expect(inviteInput()).toBeNull();
  expect(container.textContent).not.toContain("招待コードでコーチ登録");
  expect(container.textContent).not.toContain("コーチに応募する");
  expect(container.textContent).toContain(note);
  expect(container.textContent).not.toContain("コーチの登録は招待制です");
});

it("招待コードの送信が成功すると、応答の application で承認済みのタイル画面に切り替わる（#1202 T4）", async () => {
  mockAll({});
  const base = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation((path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application: null });
    if (path === "/v1/coach/invite") return Promise.resolve({ application });
    return base(path, options);
  });
  await act(async () => root.render(<CoachDashboard />));
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(inviteInput()!, "ABCD2345"); inviteInput()!.dispatchEvent(new Event("input", { bubbles: true })); });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => inviteInput()!.form!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  const posted = apiFetch.mock.calls.find(([path]) => path === "/v1/coach/invite");
  expect(posted?.[1]).toMatchObject({ method: "POST" });
  expect(JSON.parse(posted![1].body)).toMatchObject({ code: "ABCD2345", coach_terms_consent: true });
  expect(container.querySelector('nav[aria-label="コーチのメニュー"]')).not.toBeNull();
  expect(inviteInput()).toBeNull();
});

it("招待コードの送信が失敗すると、フォーム内にエラーを出し、画面は切り替わらない（#1202 T4）", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application: null });
    if (path === "/v1/coach/invite") return Promise.reject(new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { code: "招待コードが見つかりません" } } }));
    return Promise.reject(new Error(`unexpected ${path}`));
  });
  await act(async () => root.render(<CoachDashboard />));
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(inviteInput()!, "WRONG123"); inviteInput()!.dispatchEvent(new Event("input", { bubbles: true })); });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => inviteInput()!.form!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  expect(inviteInput()!.form!.textContent).toContain("招待コードが見つかりません");
  expect(container.querySelector('nav[aria-label="コーチのメニュー"]')).toBeNull();
  expect(inviteInput()).not.toBeNull();
});

it("言語が英語の利用者にはコーチ導線を英語で出す", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  expect(container.querySelector('nav[aria-label="Coach menu"]')).not.toBeNull();
  expect(tileLabels()).toContain("Reviewing (1)");
  expect(tileLabels()).toContain("Feedback");
  // 日本語の文言は出ない。
  expect(container.textContent).not.toContain("届いた依頼");
  expect(container.textContent).not.toContain("新しい依頼が");
});

it("ランチャーは高さいっぱいに広がる枠で描き、タイルは3列の正方形で並べる（#580）", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  const launcher = container.querySelector(".coach-launcher");
  expect(launcher).not.toBeNull();
  expect(launcher!.className).toContain("max-md:flex-1");
  const grid = container.querySelector("nav.grid")!;
  expect(grid.parentElement?.className).toBe("coach-tiles");
  expect(grid.parentElement?.parentElement).toBe(launcher);
  for (const tile of tileLinks()) expect(tile.className).toContain("aspect-square");
  expect(launcher!.lastElementChild?.tagName).toBe("FOOTER");
});

it("タイルは横幅駆動で固定の大きさを持たず、ラベルは省略せず折り返せる（#580・#2094）", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  const grid = container.querySelector("nav.grid")!;
  expect(grid.getAttribute("style") ?? "").not.toContain("--coach-tile");
  const labels = [...container.querySelectorAll("nav.grid a span.coach-tile-label")];
  expect(labels).toHaveLength(7);
  // 「Notification settings」のような長いラベルを省略しないため、折り返しを止めない（本体 #2094）。
  for (const label of labels) expect(label.className).not.toContain("whitespace-nowrap");
});

// 選手からの匿名の感想（本体 #911）。既存タイルの後ろに1つ足し、件数バッジは付けない。
it("「感想」タイルがあり、/coach/feedback へ遷移する", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  const tile = tileLinks().find((a) => a.getAttribute("href") === "/coach/feedback");
  expect(tile).toBeDefined();
  expect(tile!.getAttribute("aria-label")).toBe("感想");
  expect(tile!.querySelector("span.coach-tile-label")?.textContent).toBe("感想");
  expect(tile!.querySelector("span.rounded-full")).toBeNull();
  // 本体 #1014 で「履歴」を最後尾に足したので、感想はその1つ前。
  expect(tileLinks().at(-2)).toBe(tile);
  // 感想は取得しない（ホームの表示から届いた時期を推測させない）。
  expect(apiFetch.mock.calls.map((c) => c[0])).not.toContain("/v1/coach/feedback");
});

// 返却済みの添削の履歴（本体 #1014 B1）。最後尾に1つ足し、件数バッジは付けない。既存タイルの並びとバッジは変えない。
it("「履歴」タイルが最後尾にあり、/coach/history へ遷移し、バッジは付かない（#1014 B1）", async () => {
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  const tile = tileLinks().at(-1)!;
  expect(tile.getAttribute("href")).toBe("/coach/history");
  expect(tile.getAttribute("aria-label")).toBe("履歴");
  expect(tile.querySelector("span.coach-tile-label")?.textContent).toBe("履歴");
  expect(tile.querySelector("span.rounded-full")).toBeNull();
  // 既存のバッジ・点は従来どおり。
  expect(tileLabels().slice(0, 6)).toEqual([
    "対応中（1件）",
    "価格",
    "報酬・口座（要確認）",
    "プロフィール",
    "通知設定",
    "感想",
  ]);
  expect(container.querySelectorAll("nav.grid a span.rounded-full")).toHaveLength(2);
});

it("英語では History と出す（#1014）", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockAll();
  await act(async () => root.render(<CoachDashboard />));
  expect(tileLinks().at(-1)?.getAttribute("aria-label")).toBe("History");
  const feedbackTile = tileLinks().find((a) => a.getAttribute("href") === "/coach/feedback");
  expect(feedbackTile?.getAttribute("aria-label")).toBe("Feedback");
  expect(feedbackTile?.querySelector("span.coach-tile-label")?.textContent).toBe("Feedback");
  // 本体 #2094：「Notification settings」が省略されず全文出る。
  const pushTile = tileLinks().find((a) => a.getAttribute("href") === "/me/push");
  expect(pushTile?.querySelector("span.coach-tile-label")?.textContent).toBe("Notification settings");
});

function statusSection() {
  return container.querySelector('section[aria-label="受付の状態"], section[aria-label="Availability"]');
}

// mockAll の上で /v1/coach/me の GET 応答だけを差し替える。
function mockMe(me: unknown) {
  mockAll();
  const base = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation((path: string, init?: { method?: string }) =>
    path === "/v1/coach/me" && init?.method !== "PATCH" ? Promise.resolve(me) : base(path, init));
}

// 本体 #1233 W1：件数は履歴ページの上に移したので、状態カードには出さない（API が completed_review_count を返していても）。
it("状態カードには件数の行を出さず、受付状態・スイッチだけ（#1233 W1）", async () => {
  mockMe({ application, rating: { count: 3, average: 4.5, paused: false }, completed_review_count: 3 });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("今までの添削");
  expect(statusSection()?.querySelector(".min-w-0")?.textContent).toBe("受付中");
  expect(statusSection()?.querySelector('[role="switch"][aria-label="受付中"]')?.getAttribute("aria-checked")).toBe("true");
  expect(statusSection()?.querySelectorAll("p")).toHaveLength(1);
});

it("0件・キーなしでも件数の行は出ず、他は従来どおり（#1233 W1）", async () => {
  mockMe({ application, completed_review_count: 0 });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("今までの添削");

  mockAll();
  await renderFresh();
  expect(container.textContent).not.toContain("今までの添削");
  expect(statusSection()?.textContent).toContain("受付中");
  expect(tileHrefs()).toHaveLength(7);
  expect(tileLabels()).toContain("対応中（1件）");
  expect(tileLabels()).toContain("価格");
  expect(container.textContent).toContain("未払い1,050円");
});

// 本体 #2096: 英語表示の未払いは「Unpaid approx.」と空白入りで出す（Unpaidapprox. にしない）。
it("英語表示の未払いは空白入りで出す（#2096）", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockMe({ application: { ...application, country_code: "US" }, rating: { count: 3, average: 4.5, paused: false } });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).toContain("Unpaid approx.");
  expect(container.textContent).not.toContain("Unpaidapprox.");
});

it("英語でも Reviews completed so far は出さない（#1233 W1）", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockMe({ application, completed_review_count: 3 });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("Reviews completed so far");
  expect(container.textContent).not.toContain("今までの添削");
});

it("受付トグルの保存は従来どおりで、エラーは状態カードに出る（#1233 W1）", async () => {
  mockMe({ application, completed_review_count: 2 });
  const base = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation((path: string, init?: { method?: string }) =>
    path === "/v1/coach/me" && init?.method === "PATCH"
      ? Promise.resolve({ application: { ...application, on_duty: false } })
      : base(path, init));
  await act(async () => root.render(<CoachDashboard />));
  const toggle = container.querySelector<HTMLButtonElement>('[role="switch"]')!;
  await act(async () => toggle.click());
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/me", expect.objectContaining({ method: "PATCH", body: JSON.stringify({ on_duty: false }) }));
  expect(container.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("false");
  expect(statusSection()?.querySelector(".min-w-0")?.textContent).toBe("受付停止中");

  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation((path: string, init?: { method?: string }) =>
    path === "/v1/coach/me" && init?.method === "PATCH"
      ? Promise.reject(new ApiRequestError(422, { error: { code: "validation_error", message: "依頼は通知で届くので、先にこの端末で通知を受け取れるようにしてください" } }))
      : base(path, init));
  await act(async () => container.querySelector<HTMLButtonElement>('[role="switch"]')!.click());
  expect(statusSection()?.textContent).toContain("依頼は通知で届くので");
});

it("未承認・準備中の画面にも件数の行を出さない（#912 B5）", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "pending" }, completed_review_count: 4 });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("今までの添削");

  flags.enabled = false;
  mockMe({ application, completed_review_count: 4 });
  await renderFresh();
  expect(container.textContent).toContain("受付開始に向けて準備中です");
  expect(container.textContent).not.toContain("今までの添削");
});

// 本体 #1233 W4・W5：価格タイルの赤丸（プレミアム価格が未設定で、本人の手番のときだけ）。
type PlanState = { plan: "standard" | "premium"; price_yen: number | null; is_default: boolean; pending: unknown; approved: unknown };
const standardPlan: PlanState = { plan: "standard", price_yen: 1000, is_default: true, pending: null, approved: null };
const premiumUnset: PlanState = { plan: "premium", price_yen: null, is_default: false, pending: null, approved: null };
const application1233 = { id: "a1", plan: "premium", price_yen: 8000, source: "price", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", approved_at: null, applied_at: null };
function pricesWith(...plans: PlanState[]) {
  return { "/v1/coach/me/prices": { plans, min_price_yen: 500, default_price_yen: 1000 } };
}
function priceTile() {
  return tileLinks().find((a) => a.getAttribute("href") === "/coach/price")!;
}
function payoutsTile() {
  return tileLinks().find((a) => a.getAttribute("href") === "/coach/payouts")!;
}

it("プレミアム価格が未設定で申請も切り替え待ちも無いと、価格タイルに赤丸（数字なし）を付ける（#1233 W4・W5）", async () => {
  mockAll(pricesWith(standardPlan, premiumUnset));
  await act(async () => root.render(<CoachDashboard />));
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/me/prices", { token: "test" });
  const tile = priceTile();
  const dot = tile.querySelector("span.rounded-full");
  expect(dot).not.toBeNull();
  expect(dot!.className).toContain("bg-red-500");
  expect(dot!.className).toContain("-right-1");
  expect(dot!.className).toContain("-top-1");
  expect(dot!.className).not.toContain("bg-amber-400");
  expect(dot!.textContent).toBe("");
  expect(dot!.getAttribute("aria-hidden")).toBe("true");
  expect(tile.getAttribute("aria-label")).toBe("価格（要確認）");
  // 口座のオレンジ点は従来どおり（色・条件とも不変）。
  expect(payoutsTile().querySelector("span.rounded-full")?.className).toContain("bg-amber-400");
  expect(payoutsTile().getAttribute("aria-label")).toBe("報酬・口座（要確認）");
  // 対応中の数字（未対応件数）は赤丸に関係なく実件数のまま。
  expect(tileLabels()).toContain("対応中（1件）");
  expect(container.querySelectorAll("nav.grid a span.rounded-full")).toHaveLength(3);
});

it.each([
  ["承認待ちの申請がある", { ...premiumUnset, pending: { ...application1233, status: "pending" } }],
  ["承認済み・切り替え待ち", { ...premiumUnset, approved: { ...application1233, status: "approved" } }],
  ["有効価格がある", { ...premiumUnset, price_yen: 8000 }],
] as const)("%s ときは価格タイルに赤丸を付けない（#1233 W4）", async (_label, premium) => {
  mockAll(pricesWith(standardPlan, premium as PlanState));
  await act(async () => root.render(<CoachDashboard />));
  expect(priceTile().querySelector("span.rounded-full")).toBeNull();
  expect(priceTile().getAttribute("aria-label")).toBe("価格");
});

it("プレミアムの行が無い・価格の取得に失敗したときは赤丸を付けない（#1233 W4）", async () => {
  mockAll(pricesWith(standardPlan));
  await act(async () => root.render(<CoachDashboard />));
  expect(priceTile().querySelector("span.rounded-full")).toBeNull();
  expect(priceTile().getAttribute("aria-label")).toBe("価格");

  // 価格の取得失敗（mockAll は未知のパスを reject する）。ダッシュボードは通常どおり出る。
  mockAll();
  await renderFresh();
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coach/me/prices")).toBe(true);
  expect(priceTile().querySelector("span.rounded-full")).toBeNull();
  expect(priceTile().getAttribute("aria-label")).toBe("価格");
  expect(tileHrefs()).toHaveLength(7);
  expect(statusSection()?.textContent).toContain("受付中");
});

it("スタンダードが共通価格のままでも、プレミアムに有効価格があれば赤丸は付けない（#1233 B5）", async () => {
  mockAll(pricesWith({ ...standardPlan, is_default: true }, { ...premiumUnset, price_yen: 12000 }));
  await act(async () => root.render(<CoachDashboard />));
  expect(priceTile().querySelector("span.rounded-full")).toBeNull();
});

it("英語では価格タイルの赤丸を Price (needs attention) で伝える（#1233 W5）", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockAll(pricesWith(standardPlan, premiumUnset));
  await act(async () => root.render(<CoachDashboard />));
  expect(priceTile().getAttribute("aria-label")).toBe("Price (needs attention)");
});

// #911（感想タイル）は件数の移動（#1233）の後も同じホームで変わらない。
it("「感想」タイルは件数の移動後も変わらない（#911 × #1233）", async () => {
  mockMe({ application, rating: { count: 3, average: 4.5, paused: false }, completed_review_count: 3 });
  await act(async () => root.render(<CoachDashboard />));
  expect(container.textContent).not.toContain("今までの添削");
  const tile = tileLinks().find((a) => a.getAttribute("href") === "/coach/feedback");
  expect(tile?.getAttribute("aria-label")).toBe("感想");
  expect(tile?.querySelector("span.rounded-full")).toBeNull();
  // 最後尾は「履歴」（本体 #1014）、感想はその1つ前。
  expect(tileLinks().at(-2)).toBe(tile);
  expect(tileLabels()).toContain("対応中（1件）");
});

// 本体 #1593：受付中化エラーが身元情報画面を指すときはリンクを出す。
it("受付中化エラーで身元情報画面へのリンクを出す（#1593）", async () => {
  apiFetch.mockImplementation((path: string, opts?: { method?: string }) => {
    if (path === "/v1/coach/me" && opts?.method === "PATCH") {
      return Promise.reject(new ApiRequestError(422, { error: { code: "validation_error", message: "先に「身元情報」画面（/coach/commerce）で氏名・住所を登録してください", fields: { on_duty: "先に「身元情報」画面（/coach/commerce）で氏名・住所を登録してください" } } }));
    }
    if (path === "/v1/coach/me") return Promise.resolve({ application: { ...application, country_code: "US", on_duty: false } });
    if (path === "/v1/coach/requests") return Promise.resolve({ offers: [], reviewing: [] });
    if (path === "/v1/coach/me/earnings") return Promise.resolve({ unpaid_yen: 0 });
    return Promise.reject(new Error(`unexpected ${path}`));
  });
  await act(async () => root.render(<CoachDashboard />));
  const toggle = container.querySelector('[role="switch"]') as HTMLButtonElement;
  await act(async () => { toggle.click(); });
  expect(container.textContent).toContain("/coach/commerce");
  expect(container.querySelector('a[href="/coach/commerce"]')).not.toBeNull();
});

// ---- 本体 #2384：「感想」タイルに未読の感想の赤バッジ ----

function feedbackTile() {
  return tileLinks().find((a) => a.getAttribute("href") === "/coach/feedback")!;
}

function mockFeedbackUnread(result: unknown) {
  mockAll();
  const base = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation((path: string, init?: { method?: string }) => {
    if (path === "/v1/me/coaching/action-counts") {
      return result instanceof Error ? Promise.reject(result) : Promise.resolve(result);
    }
    return base(path, init);
  });
}

it("未読の感想があると「感想」タイルに件数の赤バッジを出し、件数を読み上げる（#2384）", async () => {
  mockFeedbackUnread({ player_count: 0, coach_count: 7, coach_feedback_unread_count: 3 });
  await act(async () => root.render(<CoachDashboard />));
  expect(apiFetch).toHaveBeenCalledWith("/v1/me/coaching/action-counts", { token: "test" });
  const tile = feedbackTile();
  expect(tile.getAttribute("aria-label")).toBe("感想（未読3件）");
  expect(tile.querySelector('[data-testid="count-badge"]')?.textContent).toBe("3");
  // バッジは「対応中」（従来の件数）と「感想」だけ。coach_count は対応中の件数に使わない（一覧の件数のまま）。
  const badged = tileLinks().filter((a) => a.querySelector('[data-testid="count-badge"]'));
  expect(badged.map((a) => a.getAttribute("href"))).toEqual(["/coach/reviewing", "/coach/feedback"]);
  expect(tileLabels()).toContain("対応中（1件）");
});

it("未読が2桁以上でもバッジを出し、100件以上は 99+ にする（#2384）", async () => {
  mockFeedbackUnread({ coach_feedback_unread_count: 12 });
  await act(async () => root.render(<CoachDashboard />));
  expect(feedbackTile().querySelector('[data-testid="count-badge"]')?.textContent).toBe("12");
  await act(async () => root.unmount());
  root = createRoot(container);
  mockFeedbackUnread({ coach_feedback_unread_count: 150 });
  await act(async () => root.render(<CoachDashboard />));
  expect(feedbackTile().querySelector('[data-testid="count-badge"]')?.textContent).toBe("99+");
  expect(feedbackTile().getAttribute("aria-label")).toBe("感想（未読150件）");
});

it.each([
  ["0件", { coach_feedback_unread_count: 0 }],
  ["キーなし", { player_count: 0, coach_count: 0 }],
  ["取得失敗", new Error("network")],
])("未読の感想が%sなら「感想」タイルにバッジを出さず、画面はそのまま出る（#2384）", async (_name, result) => {
  mockFeedbackUnread(result);
  await act(async () => root.render(<CoachDashboard />));
  const tile = feedbackTile();
  expect(tile.getAttribute("aria-label")).toBe("感想");
  expect(tile.querySelector('[data-testid="count-badge"]')).toBeNull();
  expect(tileLabels()).toContain("対応中（1件）");
});

it("英語表示では未読の読み上げも英語になる（#2384）", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  mockFeedbackUnread({ coach_feedback_unread_count: 2 });
  await act(async () => root.render(<CoachDashboard />));
  expect(feedbackTile().getAttribute("aria-label")).toBe("Feedback (2 unread)");
});
