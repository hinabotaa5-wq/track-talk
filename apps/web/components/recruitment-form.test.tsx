/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

// 本体 #1437：募集の写真入力に名前（aria-label）を付け、エラーは role="alert" で出す。
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "token", session: { user: { id: "u1" } } }) }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: vi.fn() }));

const { RecruitmentForm } = await import("./recruitment-form");

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it("写真のファイル入力に aria-label が付いている", async () => {
  await act(async () => root.render(<RecruitmentForm />));
  const input = container.querySelector<HTMLInputElement>('input[type="file"]');
  expect(input).not.toBeNull();
  expect(input?.getAttribute("aria-label")).toBe("チームの写真");
});

it("入力が足りないまま送信すると、エラーが role=alert で出る", async () => {
  await act(async () => root.render(<RecruitmentForm />));
  const form = container.querySelector("form");
  expect(form).not.toBeNull();
  await act(async () => {
    form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  const alert = container.querySelector('[role="alert"]');
  expect(alert).not.toBeNull();
  expect(alert?.textContent).not.toBe("");
});
