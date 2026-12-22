/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { GuardianLinkForm } from "./guardian-link-form";

// 保護者リンクの送り直し（同種ミス修正レーンA）：
// 同意済みでも同じアドレスへ管理用リンクを送り直せること、
// 初期取得に失敗したら状態不明のまま送信欄を出さず、エラーと再読み込みを出すこと。
const api = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({
  ...(await original<typeof import("@/lib/api")>()),
  apiFetch: (...args: unknown[]) => api(...args),
}));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  api.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

async function render() {
  await act(async () => root.render(<GuardianLinkForm token="tok" />));
  await act(async () => {
    await Promise.resolve();
  });
}

it("同意済みでも同じアドレスへ送り直す導線と期限を出す", async () => {
  const guardian = { status: "consented", guardian_email: "parent@example.com" };
  api.mockImplementation((path: string) =>
    Promise.resolve(path === "/v1/me/coaching" ? { guardian } : guardian),
  );
  await render();
  expect(container.textContent).toContain("保護者が同意済み");
  expect(container.textContent).toContain("リンクは発行から30日間有効です");
  // 送り先は固定なのでアドレス入力欄は出さない。
  expect(container.querySelector('input[type="email"]')).toBeNull();
  const button = [...container.querySelectorAll("button")].find((b) => b.textContent?.includes("送り直す"));
  expect(button).toBeTruthy();
  await act(async () => {
    button?.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  await act(async () => {
    await Promise.resolve();
  });
  const post = api.mock.calls.find(([path]) => path === "/v1/me/guardian-link");
  expect(post?.[1]).toMatchObject({ method: "POST", body: "{}" });
  expect(container.textContent).toContain("parent@example.com にメールを送りました");
  expect(container.textContent).toContain("発行から30日間有効");
});

it("初期取得に失敗したら送信欄を出さず、エラーと再読み込みを出す。再読み込みで回復する", async () => {
  api.mockRejectedValueOnce(new Error("network"));
  await render();
  expect(container.textContent).toContain("読み込みに失敗しました");
  expect(container.textContent).not.toContain("まだ保護者にメールを送っていません");
  expect(container.querySelector('input[type="email"]')).toBeNull();
  expect(container.querySelector("form")).toBeNull();
  const reload = [...container.querySelectorAll("button")].find((b) => b.textContent === "再読み込み");
  expect(reload).toBeTruthy();

  api.mockResolvedValue({ guardian: null });
  await act(async () => {
    reload?.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  await act(async () => {
    await Promise.resolve();
  });
  expect(container.textContent).toContain("まだ保護者にメールを送っていません");
  expect(container.querySelector('input[type="email"]')).not.toBeNull();
});
