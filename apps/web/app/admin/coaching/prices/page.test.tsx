/** @vitest-environment jsdom */
import { ConfirmProvider } from "@/components/confirm-dialog";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AdminCoachPriceApplication } from "@/lib/coach-price";
import Page from "./page";

// 価格申請の管理画面（本体 #1108）：一覧は利用者と組で持ち、切り替え・履歴復帰で前の利用者の分を出さない（#1011 の方式）。
const auth = vi.hoisted(() => ({ token: "tok-a" as string | null, session: { user: { id: "admin-a" } } as { user: { id: string } } | null }));
const api = vi.hoisted(() => vi.fn());
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => api(...args) }));

function application(coachName: string): AdminCoachPriceApplication {
  return {
    id: `app-${coachName}`, coach_id: "coach-1", coach_name: coachName, coach_status: "approved", coach_country_code: "JP",
    plan: "standard", price_yen: 2000, current_price_yen: 1000, source: "price", status: "pending",
    created_at: "2026-11-26T00:00:00Z", updated_at: "2026-11-26T00:00:00Z", approved_at: null, approved_by_id: null, applied_at: null,
    rejected_at: null, rejected_by_id: null, rejection_reason: null,
  };
}
const respond = (apps: AdminCoachPriceApplication[]) => (path: string) =>
  Promise.resolve(path.includes("coach-prices") ? { applications: apps } : { applications: [] });

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  auth.token = "tok-a"; auth.session = { user: { id: "admin-a" } };
  api.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

async function render() {
  await act(async () => root.render(<ConfirmProvider><Page /></ConfirmProvider>));
  await act(async () => { await Promise.resolve(); });
}

it("利用者を切り替えると、前の利用者の申請一覧は新しい取得が終わるまで出さない（本体 #1108 T1）", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  expect(container.textContent).toContain("コーチ甲");
  let resolveNext!: (value: { applications: AdminCoachPriceApplication[] }) => void;
  const next = new Promise<{ applications: AdminCoachPriceApplication[] }>((res) => { resolveNext = res; });
  api.mockImplementation((path: string) => (path.includes("coach-prices") ? next : Promise.resolve({ applications: [] })));
  auth.token = "tok-b"; auth.session = { user: { id: "admin-b" } };
  await render();
  expect(container.textContent).not.toContain("コーチ甲");
  await act(async () => { resolveNext({ applications: [application("コーチ乙")] }); });
  await act(async () => { await Promise.resolve(); });
  expect(container.textContent).toContain("コーチ乙");
});

it("履歴キャッシュから戻ったら（pageshow persisted）申請一覧を取り直す（本体 #1108 T2）", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  expect(container.textContent).toContain("コーチ甲");
  api.mockClear();
  api.mockImplementation(respond([application("コーチ乙")]));
  const restored = new Event("pageshow");
  Object.defineProperty(restored, "persisted", { value: true });
  await act(async () => { window.dispatchEvent(restored); });
  await act(async () => { await Promise.resolve(); });
  expect(api.mock.calls.some(([path]) => String(path).includes("coach-prices"))).toBe(true);
  expect(container.textContent).toContain("コーチ乙");
});

// 本体 #1278 T5: 申請行は glass カード。
it("価格申請の行は glass カードで描画する", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  const li = [...container.querySelectorAll("li")].find((el) => el.textContent?.includes("コーチ甲"))!;
  expect(li.className).toContain("glass");
  expect(li.className).toContain("bg-white/10");
});

// 本体 #1551 T10：承認待ちの行の却下（2段階）と、却下した行の表示。
function buttonByText(scope: ParentNode, text: string) {
  return [...scope.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement | undefined;
}

async function typeReason(textarea: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  await act(async () => {
    setter.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

it("冒頭文は承認・却下の両方を案内する（本体 #1551）", async () => {
  api.mockImplementation(respond([]));
  await render();
  expect(container.textContent).toContain("申請を承認または却下します。");
  expect(container.textContent).toContain("却下した申請はコーチに通知され、申請し直すことができます。");
  expect(container.textContent).not.toContain("申請はすべて承認します。承認しても");
});

it("却下するを押すと理由欄と確定・やめるが出て、やめるでは何も送らない（本体 #1551 T10）", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  const li = container.querySelector("li")!;
  expect(buttonByText(li, "承認する")).toBeTruthy();
  await act(async () => buttonByText(li, "却下する")!.click());
  const textarea = li.querySelector("textarea")!;
  expect(textarea.dataset.charLimit).toBe("500");
  expect(textarea.placeholder).toBe("却下理由（必須・コーチに表示されます）");
  expect(buttonByText(li, "承認する")).toBeUndefined();
  api.mockClear();
  await act(async () => buttonByText(li, "やめる")!.click());
  expect(li.querySelector("textarea")).toBeNull();
  expect(buttonByText(li, "承認する")).toBeTruthy();
  expect(api.mock.calls.some(([path]) => String(path).includes("/reject"))).toBe(false);
});

it("理由を入れて却下を確定すると API を呼び、一覧を取り直して却下の行を出す（本体 #1551 T10）", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  const li = container.querySelector("li")!;
  await act(async () => buttonByText(li, "却下する")!.click());
  await typeReason(li.querySelector("textarea")!, "相場から大きく外れています");
  const rejected: AdminCoachPriceApplication = {
    ...application("コーチ甲"), status: "rejected", rejected_at: "2026-12-10T03:00:00Z", rejected_by_id: "admin-1", rejection_reason: "相場から大きく外れています",
  };
  api.mockImplementation((path: string) => Promise.resolve(path.includes("/reject") ? { application: rejected } : path.includes("coach-prices") ? { applications: [rejected] } : { applications: [] }));
  await act(async () => buttonByText(li, "却下を確定する")!.click());
  await act(async () => { await Promise.resolve(); });
  expect(api).toHaveBeenCalledWith("/v1/admin/coaching/coach-prices/app-コーチ甲/reject", { method: "POST", token: "tok-a", body: JSON.stringify({ reason: "相場から大きく外れています" }) });
  const row = container.querySelector("li")!;
  expect(row.textContent).toContain("却下");
  expect(row.textContent).toContain("admin-1");
  expect(row.textContent).toContain("理由：相場から大きく外れています");
  expect(row.querySelector("button")).toBeNull();
  expect(row.querySelector("textarea")).toBeNull();
});

it("却下の送信中は承認・却下のボタンを押せず、二重に送らない。失敗はエラーに出す（本体 #1551 T10）", async () => {
  const other = { ...application("コーチ乙"), id: "app-other" };
  api.mockImplementation(respond([application("コーチ甲"), other]));
  await render();
  const [first, second] = [...container.querySelectorAll("li")];
  await act(async () => buttonByText(first, "却下する")!.click());
  await typeReason(first.querySelector("textarea")!, "理由");
  let fail!: (e: Error) => void;
  const inflight = new Promise((_, rej) => { fail = rej; });
  api.mockImplementation((path: string) => (path.includes("/reject") ? inflight : Promise.resolve({ applications: [] })));
  const confirm = buttonByText(first, "却下を確定する")!;
  await act(async () => confirm.click());
  expect(confirm.disabled).toBe(true);
  expect(buttonByText(second, "承認する")!.disabled).toBe(true);
  expect(buttonByText(second, "却下する")!.disabled).toBe(true);
  await act(async () => confirm.click());
  expect(api.mock.calls.filter(([path]) => String(path).includes("/reject"))).toHaveLength(1);
  await act(async () => { fail(new Error("boom")); await Promise.resolve(); });
  await act(async () => { await Promise.resolve(); });
  expect(container.querySelector('[role="alert"]')).toBeTruthy();
  expect(first.querySelector("textarea")).toBeTruthy();
});

it("理由なしの却下の行は理由を出さない（本体 #1551 T10）", async () => {
  api.mockImplementation(respond([{ ...application("コーチ甲"), status: "rejected", rejected_at: "2026-12-10T03:00:00Z", rejected_by_id: null }]));
  await render();
  const row = container.querySelector("li")!;
  expect(row.textContent).toContain("却下");
  expect(row.textContent).not.toContain("理由：");
  expect(row.querySelector("button")).toBeNull();
});

// 本体 #1650 T6：理由が空・空白のみでは却下を確定できない。
it("#1650 T6: 理由未入力では却下を確定できず、入力すると押せる", async () => {
  api.mockImplementation(respond([application("コーチ甲")]));
  await render();
  const li = container.querySelector("li")!;
  await act(async () => buttonByText(li, "却下する")!.click());
  const confirm = buttonByText(li, "却下を確定する")!;
  expect(confirm.disabled).toBe(true);
  await typeReason(li.querySelector("textarea")!, "   ");
  expect(buttonByText(li, "却下を確定する")!.disabled).toBe(true);
  await typeReason(li.querySelector("textarea")!, "表示内容と整合しません");
  expect(buttonByText(li, "却下を確定する")!.disabled).toBe(false);
  expect(api.mock.calls.some(([path]) => String(path).includes("/reject"))).toBe(false);
});

// 穴調査 8-5：承認は取り消せないので、コーチ名・プラン・新旧の価格を出して確かめてから送る。
it("承認するは確認画面にコーチ名と新旧の価格を出し、確かめてから送る", async () => {
  api.mockImplementation(respond([application("コーチ乙")]));
  await render();
  const li = container.querySelector("li")!;
  await act(async () => buttonByText(li, "承認する")!.click());
  expect(api.mock.calls.some(([path]) => String(path).includes("/approve"))).toBe(false);
  const dialog = container.querySelector('[role="alertdialog"]')!;
  expect(dialog.textContent).toContain("コーチ乙 の価格申請を承認しますか？");
  expect(dialog.textContent).toContain("1,000円 → 2,000円");
  expect(dialog.textContent).toContain("承認は取り消せません");
  const ok = [...dialog.querySelectorAll("button")].find((b) => b.textContent === "承認する")!;
  await act(async () => ok.click());
  await act(async () => { await Promise.resolve(); });
  expect(api.mock.calls.some(([path, init]) => String(path) === "/v1/admin/coaching/coach-prices/app-コーチ乙/approve" && (init as { method?: string })?.method === "POST")).toBe(true);
});
