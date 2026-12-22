/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { MyReviewRequestListItem } from "@/lib/types";
import Page from "./page";

const mocks = vi.hoisted(() => ({ api: vi.fn(), router: { replace: vi.fn() }, query: "" }));
vi.mock("next/navigation", () => ({ useRouter: () => mocks.router, useSearchParams: () => new URLSearchParams(mocks.query) }));
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));
const auth = vi.hoisted(() => ({ token: "test" as string | null, loading: false, session: { user: { id: "athlete" } } as { user: { id: string } } | null }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

// 一覧の応答は6項目＋plan だけ（本体 #1072・#1053）。
const oneRequest: MyReviewRequestListItem = {
  id: "req-1",
  plan: "standard",
  event: "100m",
  status: "in_review",
  canceled_at: null,
  withdrawal: null,
  created_at: "2026-11-17T00:00:00Z",
};

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset();
  mocks.router.replace.mockReset();
  mocks.query = "";
  auth.token = "test";
  auth.session = { user: { id: "athlete" } };
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });
async function render() { await act(async () => root.render(<Page />)); }

it("依頼0件では案内文とコーチング（/coaching）へのリンクを出し、新しく頼むと /coaching/new リンクは出さない", async () => {
  mocks.api.mockResolvedValue({ requests: [], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("スタンダードの依頼");
  expect(container.textContent).toContain("まだ依頼はありません。");
  expect(container.textContent).toContain("から依頼できます。");
  const coachList = container.querySelector('a[href="/coaching"]');
  expect(coachList?.textContent).toBe("コーチング");
  expect(coachList?.className).toContain("text-blue-300");
  expect(coachList?.className).toContain("underline");
  expect(container.textContent).not.toContain("新しく頼む");
  expect(container.querySelector('a[href="/coaching/new"]')).toBeNull();
});

it("依頼が1件あるときは案内文も新しく頼むも出さず、依頼行は詳細へリンクする", async () => {
  mocks.api.mockResolvedValue({ requests: [oneRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("スタンダードの依頼");
  expect(container.textContent).not.toContain("まだ依頼はありません。");
  expect(container.textContent).not.toContain("から依頼できます。");
  expect(container.textContent).not.toContain("新しく頼む");
  expect(container.querySelector('a[href="/coaching/new"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching/requests/req-1"]')).not.toBeNull();
});

it("6項目だけの応答で、種目・状態ラベル・キャンセル・コーチ返却を出し分ける", async () => {
  mocks.api.mockResolvedValue({
    requests: [
      oneRequest,
      { ...oneRequest, id: "req-2", status: "canceled", canceled_at: "2026-11-17T01:00:00Z" },
      { ...oneRequest, id: "req-3", status: "queued", withdrawal: { withdrawn_at: "2026-11-17T02:00:00Z", from_status: "in_review", reason: "", reason_code: null } },
    ],
    meta: {},
  });
  await render();
  expect(mocks.api.mock.calls[0][0]).toBe("/v1/me/coaching/requests?per_page=50");
  const rows = [...container.querySelectorAll("li")];
  expect(rows.map((li) => li.querySelector("a")?.getAttribute("href"))).toEqual(["/coaching/requests/req-1", "/coaching/requests/req-2", "/coaching/requests/req-3"]);
  expect(rows[0].textContent).toContain("100m");
  expect(rows[1].textContent).toContain("依頼をキャンセルしました");
  expect(rows[2].textContent).toContain("コーチの都合で終了しました");
  expect(rows[0].textContent).not.toContain("依頼をキャンセルしました");
  expect(rows[0].textContent).not.toContain("コーチの都合で終了しました");
});

// ---- 本体 #1267：プランで出し分ける ----
const premiumRequest: MyReviewRequestListItem = { ...oneRequest, id: "req-p", plan: "premium", events: ["100m", "200m"] };
const rowHrefs = () => [...container.querySelectorAll("li a")].map((a) => a.getAttribute("href"));

it("クエリなしはスタンダードの依頼だけを「スタンダードの依頼」として出し、プレミアムを混ぜない（テスト4）", async () => {
  mocks.api.mockResolvedValue({ requests: [oneRequest, premiumRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("スタンダードの依頼");
  expect(rowHrefs()).toEqual(["/coaching/requests/req-1"]);
  expect(container.querySelector('[data-testid="premium-badge"]')).toBeNull();
  expect(mocks.api.mock.calls[0][0]).toBe("/v1/me/coaching/requests?per_page=50");
});

it("?plan=premium はプレミアムの依頼だけを「プレミアムの依頼」としてバッジ付きで出す（テスト5）", async () => {
  mocks.query = "plan=premium";
  mocks.api.mockResolvedValue({ requests: [oneRequest, premiumRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("プレミアムの依頼");
  expect(rowHrefs()).toEqual(["/coaching/requests/req-p"]);
  expect(container.querySelector('li [data-testid="premium-badge"]')).not.toBeNull();
  expect(container.querySelector("li")?.textContent).toContain("100m、200m");
  // 取得は従来どおり（クライアント側で絞り込む）。
  expect(mocks.api.mock.calls[0][0]).toBe("/v1/me/coaching/requests?per_page=50");
});

it("未知の plan（?plan=foo）はスタンダードとして出す（テスト6）", async () => {
  mocks.query = "plan=foo";
  mocks.api.mockResolvedValue({ requests: [oneRequest, premiumRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("スタンダードの依頼");
  expect(rowHrefs()).toEqual(["/coaching/requests/req-1"]);
});

it("絞り込み後に0件なら、どちらのビューも従来の案内文を出す（テスト7）", async () => {
  mocks.api.mockResolvedValue({ requests: [premiumRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("スタンダードの依頼");
  expect(container.textContent).toContain("まだ依頼はありません。");
  expect(container.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチング");
  expect(container.querySelectorAll("li")).toHaveLength(0);

  await act(async () => root.unmount());
  root = createRoot(container);
  mocks.query = "plan=premium";
  mocks.api.mockResolvedValue({ requests: [oneRequest], meta: {} });
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("プレミアムの依頼");
  expect(container.textContent).toContain("まだ依頼はありません。");
  expect(container.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチング");
  expect(container.querySelectorAll("li")).toHaveLength(0);
});

it("プレミアムの一覧で未ログインなら、戻り先に plan=premium を含めてログインへ寄せる（テスト8）", async () => {
  mocks.query = "plan=premium";
  auth.token = null;
  auth.session = null;
  await render();
  expect(mocks.router.replace).toHaveBeenCalledWith(`/login?next=${encodeURIComponent("/me/coaching/requests?plan=premium")}`);
  expect(mocks.api).not.toHaveBeenCalled();
});

it("クエリなしで未ログインなら、戻り先はクエリなしの一覧", async () => {
  auth.token = null;
  auth.session = null;
  await render();
  expect(mocks.router.replace).toHaveBeenCalledWith(`/login?next=${encodeURIComponent("/me/coaching/requests")}`);
});

// 本体 #2095：回答を開いた依頼には、スタンダード・プレミアムとも「開封済み」を付け、
// 状態は「回答済み」と出す。開いていないものには付けない。
it.each([
  ["スタンダード", "", { ...oneRequest, id: "req-open", status: "returned" as const, athlete_opened_at: "2026-11-18T00:00:00Z" }],
  ["プレミアム", "plan=premium", { ...premiumRequest, id: "req-open", status: "returned" as const, athlete_opened_at: "2026-11-18T00:00:00Z" }],
])("%sの一覧で開いた回答に「開封済み」と「回答済み」を出す（本体 #2095）", async (_label, query, opened) => {
  mocks.query = query;
  const unopened = { ...opened, id: "req-unopened", athlete_opened_at: null };
  mocks.api.mockResolvedValue({ requests: [opened, unopened], meta: {} });
  await render();
  const rows = [...container.querySelectorAll("li")];
  expect(rows).toHaveLength(2);
  expect(rows[0].textContent).toContain("回答済み");
  expect(rows[0].textContent).toContain("開封済み");
  expect(rows[0].textContent).not.toContain("返却済み");
  expect(rows[1].textContent).toContain("回答済み");
  expect(rows[1].textContent).not.toContain("開封済み");
});

it("読み込みに失敗したらエラーと再試行を出し、再試行で一覧を取り直す", async () => {
  mocks.api.mockRejectedValueOnce(new Error("network"));
  mocks.api.mockResolvedValue({ requests: [oneRequest], meta: { page: 1, per_page: 50, total: 73 } });
  await render();
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
  const button = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度読み込む");
  expect(button).toBeTruthy();
  await act(async () => button?.click());
  expect(mocks.api).toHaveBeenCalledTimes(2);
  expect(container.querySelectorAll("li")).toHaveLength(1);
  // 全73件中1件しか返っていない応答でも、打ち切りは隠さない。
  expect(container.textContent).toContain("最新1件を表示しています（全73件）");
});

it("50件を超えるときは「さらに前の依頼を見る」で次のページを足し、全件そろえばボタンを消す（点検 L3）", async () => {
  const make = (n: number): MyReviewRequestListItem => ({ ...oneRequest, id: `req-${n}` });
  mocks.api.mockImplementation(async (path: string) => (
    path.includes("page=2")
      ? { requests: [make(50), make(51), make(52)], meta: { page: 2, per_page: 50, total: 52 } }
      : { requests: Array.from({ length: 50 }, (_, i) => make(i + 1)), meta: { page: 1, per_page: 50, total: 52 } }
  ));
  await render();
  expect(container.querySelectorAll("li")).toHaveLength(50);
  expect(container.textContent).toContain("最新50件を表示しています（全52件）");
  const more = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "さらに前の依頼を見る");
  expect(more).toBeTruthy();
  await act(async () => more?.click());
  expect(mocks.api).toHaveBeenLastCalledWith("/v1/me/coaching/requests?per_page=50&page=2", { token: "test" });
  // 境目で重なった req-50 は1回だけ。
  expect(container.querySelectorAll("li")).toHaveLength(52);
  expect(container.textContent).not.toContain("さらに前の依頼を見る");
  expect(container.textContent).not.toContain("最新");
});

it("次のページの取得に失敗したら一覧は残したまま、エラーを出してもう一度押せる", async () => {
  mocks.api.mockResolvedValueOnce({ requests: [oneRequest], meta: { page: 1, per_page: 50, total: 60 } });
  mocks.api.mockRejectedValueOnce(new Error("network"));
  await render();
  const more = () => Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "さらに前の依頼を見る");
  await act(async () => more()?.click());
  expect(container.querySelectorAll("li")).toHaveLength(1);
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
  expect(more()?.disabled).toBe(false);
});
