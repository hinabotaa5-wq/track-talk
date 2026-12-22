/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import ContactPage from "./page";

const mocks = vi.hoisted(() => ({ api: vi.fn(), router: { replace: vi.fn() } }));
vi.mock("next/navigation", () => ({ useRouter: () => mocks.router }));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: { user: { id: "athlete", email: "athlete@example.com" } }, token: "token", loading: false }),
}));
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => mocks.api(...args),
}));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  mocks.api.mockReset();
  mocks.router.replace.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});
async function render() { await act(async () => root.render(<ContactPage />)); }

const inquiry = {
  id: "inq-1",
  category: "bug",
  subject: "表示が崩れます",
  body: "本文です",
  contact_email: "reply@example.com",
  created_at: "2026-12-20T00:00:00Z",
};

it("送信履歴に返信先を出し、全件数が表示を超えるときは打ち切りを出す", async () => {
  mocks.api.mockResolvedValue({ inquiries: [inquiry], meta: { page: 1, per_page: 50, total: 60 } });
  await render();
  expect(mocks.api).toHaveBeenCalledWith("/v1/me/inquiries?per_page=50", { token: "token" });
  expect(container.textContent).toContain("返信先: reply@example.com");
  expect(container.textContent).toContain("最新1件を表示しています（全60件）");
});

it("履歴の取得に失敗したら「まだありません」と言わず、再試行で取り直す", async () => {
  mocks.api.mockRejectedValueOnce(new Error("network"));
  mocks.api.mockResolvedValue({ inquiries: [inquiry], meta: { page: 1, per_page: 50, total: 1 } });
  await render();
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("送信履歴の取得に失敗しました");
  expect(container.textContent).not.toContain("まだお問い合わせはありません");
  const button = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度読み込む");
  expect(button).toBeTruthy();
  await act(async () => button?.click());
  expect(mocks.api).toHaveBeenCalledTimes(2);
  expect(container.textContent).toContain("表示が崩れます");
});

it("返信先を入力すると送信前に宛先を確認でき、送信後も宛先を出す", async () => {
  mocks.api.mockImplementation(async (_path: string, init?: { method?: string }) => {
    if (init?.method === "POST") return { ...inquiry, id: "inq-2", subject: "件名です" };
    return { inquiries: [], meta: { page: 1, per_page: 50, total: 0 } };
  });
  await render();
  const setValue = async (selector: string, value: string) => {
    const el = container.querySelector<HTMLInputElement | HTMLTextAreaElement>(selector)!;
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(el, value);
    await act(async () => {
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
    });
  };
  await setValue('input[type="email"]', "reply@example.com");
  expect(container.textContent).toContain("返信は reply@example.com へ送ります。送信前に確認してください。");
  await setValue('input[aria-label="件名"]', "件名です");
  await setValue('textarea[aria-label="内容"]', "本文です");
  await act(async () => {
    container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(container.textContent).toContain("送信しました。返信は reply@example.com へ送ります。");
  expect(container.textContent).toContain("返信先: reply@example.com");
});

it("ログイン中メールと依頼IDを初期入力する（本体 #2282）", async () => {
  mocks.api.mockResolvedValue({ inquiries: [], meta: { page: 1, per_page: 50, total: 0 } });
  window.history.replaceState({}, "", "/me/contact?request=123e4567-e89b-12d3-a456-426614174000");
  try {
    await render();
    expect(container.querySelector<HTMLInputElement>('input[type="email"]')?.value).toBe("athlete@example.com");
    expect(container.querySelector<HTMLInputElement>('input[aria-label="件名"]')?.value).toBe("依頼についての問い合わせ");
    expect(container.querySelector<HTMLTextAreaElement>('textarea[aria-label="内容"]')?.value).toContain("対象の依頼ID: 123e4567-e89b-12d3-a456-426614174000");
  } finally {
    window.history.replaceState({}, "", "/me/contact");
  }
});

it("UUIDでない依頼IDは初期入力しない（本体 #2282）", async () => {
  mocks.api.mockResolvedValue({ inquiries: [], meta: { page: 1, per_page: 50, total: 0 } });
  window.history.replaceState({}, "", "/me/contact?request=not-a-uuid");
  try {
    await render();
    expect(container.querySelector<HTMLInputElement>('input[aria-label="件名"]')?.value).toBe("");
    expect(container.querySelector<HTMLTextAreaElement>('textarea[aria-label="内容"]')?.value).toBe("");
  } finally {
    window.history.replaceState({}, "", "/me/contact");
  }
});
