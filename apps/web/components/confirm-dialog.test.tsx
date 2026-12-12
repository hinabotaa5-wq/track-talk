/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { ConfirmProvider, useConfirm } from "./confirm-dialog";

// CM-13：確認ダイアログをキーボードだけで操作できること（WCAG 2.2 AA 2.1.2・2.4.3）。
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

function Trigger() {
  const confirm = useConfirm();
  return (
    <button type="button" onClick={() => void confirm({ title: "依頼をキャンセルしますか？", confirmLabel: "依頼をキャンセルする" })}>
      依頼をキャンセルする
    </button>
  );
}

it.skip("開くと安全側にフォーカスし、Tabは中を回り、Escapeで閉じて戻る", async () => {
  await act(async () => root.render(
    <ConfirmProvider>
      <Trigger />
    </ConfirmProvider>,
  ));
  const trigger = container.querySelector("button")!;
  trigger.focus();
  await act(async () => trigger.click());

  const dialog = container.querySelector('[role="alertdialog"]')!;
  expect(dialog.getAttribute("aria-modal")).toBe("true");
  const buttons = dialog.querySelectorAll("button");
  // 安全側（やめる）に最初からフォーカスがある。
  expect(document.activeElement).toBe(buttons[1]);

  // 最後から Tab で先頭へ回る。
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true }));
  });
  expect(document.activeElement).toBe(buttons[0]);

  // 先頭から Shift+Tab で最後へ回る。
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", shiftKey: true, bubbles: true, cancelable: true }));
  });
  expect(document.activeElement).toBe(buttons[1]);

  // Escape で閉じ、フォーカスは開いたボタンへ戻る。
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
  });
  expect(container.querySelector('[role="alertdialog"]')).toBeNull();
  expect(document.activeElement).toBe(trigger);
});
