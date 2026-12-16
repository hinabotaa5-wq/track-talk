/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CoachingMe } from "@/lib/types";
import Page from "./page";

// マイコーチング画面（本体 #1108）：取得した内容は利用者と組で持ち、切り替え・履歴復帰で前の利用者の分を出さない（#1011 の方式）。
// チケット残高の表示は本体 #1909 で廃止した。
const auth = vi.hoisted(() => ({ token: "tok-a" as string | null, session: { user: { id: "user-a" } } as { user: { id: string } } | null, loading: false }));
const api = vi.hoisted(() => vi.fn());
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => api(...args) }));

const meA: CoachingMe = { birth_month: "1995-04", is_minor: false, guardian: null, push_devices: 0 };
const meB: CoachingMe = { birth_month: "1990-01", is_minor: false, guardian: null, push_devices: 0 };

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  auth.token = "tok-a"; auth.session = { user: { id: "user-a" } };
  api.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

async function render() {
  await act(async () => root.render(<Page />));
  await act(async () => { await Promise.resolve(); });
}

it("利用者を切り替えると、前の利用者の準備状況は新しい取得が終わるまで出さない（本体 #1108 T1）", async () => {
  api.mockImplementation(() => Promise.resolve(meA));
  await render();
  expect(container.textContent).toContain("継続プランの準備");
  expect(container.textContent).toContain("1995年4月");
  expect(container.textContent).not.toContain("チケット");
  let resolveMe!: (value: CoachingMe) => void;
  api.mockImplementation(() => new Promise<CoachingMe>((res) => { resolveMe = res; }));
  auth.token = "tok-b"; auth.session = { user: { id: "user-b" } };
  await render();
  expect(container.textContent).not.toContain("1995年4月");
  expect(container.textContent).not.toContain("継続プランの準備");
  await act(async () => { resolveMe(meB); });
  await act(async () => { await Promise.resolve(); });
  expect(container.textContent).toContain("1990年1月");
  expect(container.textContent).toContain("継続プランの準備");
});

it("履歴キャッシュから戻ったら（pageshow persisted）準備状況を取り直す（本体 #1108 T2）", async () => {
  api.mockImplementation(() => Promise.resolve(meA));
  await render();
  expect(container.textContent).toContain("1995年4月");
  api.mockClear();
  api.mockImplementation(() => Promise.resolve(meB));
  const restored = new Event("pageshow");
  Object.defineProperty(restored, "persisted", { value: true });
  await act(async () => { window.dispatchEvent(restored); });
  await act(async () => { await Promise.resolve(); });
  const paths = api.mock.calls.map(([path]) => path);
  expect(paths).toContain("/v1/me/coaching");
  expect(paths).not.toContain("/v1/me/coaching/tickets");
  expect(container.textContent).toContain("1990年1月");
});
