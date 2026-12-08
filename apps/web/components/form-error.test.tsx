/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { FormError } from "./form-error";

// 本体 #1437：フォームのエラー文は role="alert" で読み上げ対象にする。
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

it("エラー文を role=alert で出す", async () => {
  await act(async () => root.render(<FormError message="入力を確認してください" />));
  const alert = container.querySelector('[role="alert"]');
  expect(alert?.textContent).toBe("入力を確認してください");
  expect(alert?.className).toContain("text-red-400");
});

it("文がなければ何も出さない", async () => {
  await act(async () => root.render(<FormError message="" />));
  expect(container.querySelector('[role="alert"]')).toBeNull();
  await act(async () => root.render(<FormError message={null} />));
  expect(container.querySelector('[role="alert"]')).toBeNull();
  await act(async () => root.render(<FormError />));
  expect(container.querySelector('[role="alert"]')).toBeNull();
});
