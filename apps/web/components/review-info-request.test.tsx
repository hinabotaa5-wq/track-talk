/** @vitest-environment jsdom */
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CoachInfoRequestForm, ResubmitForm, SentBanner } from "./review-info-request";
import type { ReviewRequest } from "@/lib/types";

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.useFakeTimers();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

it("再レンダーで3秒の期限を延ばさず、消去後に文言が変わっても復活しない", async () => {
  await act(async () => root.render(<StrictMode><SentBanner text="返答を送りました" /></StrictMode>));
  expect(vi.getTimerCount()).toBe(1);
  await act(async () => vi.advanceTimersByTime(2000));
  await act(async () => root.render(<StrictMode><SentBanner text="Response sent" /></StrictMode>));
  await act(async () => vi.advanceTimersByTime(999));
  expect(document.querySelector('[role="status"]')?.textContent).toBe("Response sent");
  await act(async () => vi.advanceTimersByTime(1));
  expect(document.querySelector('[role="status"]')).toBeNull();
  await act(async () => root.render(<StrictMode><SentBanner text="返答を送りました" /></StrictMode>));
  expect(document.querySelector('[role="status"]')).toBeNull();
});

it("3秒前のアンマウントでタイマーを破棄する", async () => {
  const clear = vi.spyOn(globalThis, "clearTimeout");
  await act(async () => root.render(<SentBanner text="差し戻しました" />));
  expect(vi.getTimerCount()).toBe(1);
  await act(async () => root.render(null));
  expect(clear).toHaveBeenCalledTimes(1);
  expect(vi.getTimerCount()).toBe(0);
  await act(async () => vi.advanceTimersByTime(3000));
  expect(document.querySelector('[role="status"]')).toBeNull();
});

// 本体 #2095：「返答を送りました」は上部ではなく画面中央のカードで出す。操作は止めない。
it("画面中央のカードで出し、操作を止めない（本体 #2095）", async () => {
  await act(async () => root.render(<SentBanner text="返答を送りました" />));
  const status = document.querySelector('[role="status"]')!;
  expect(status.textContent).toBe("返答を送りました");
  const overlay = status.parentElement!;
  expect(overlay.className).toContain("fixed");
  expect(overlay.className).toContain("inset-0");
  expect(overlay.className).toContain("items-center");
  expect(overlay.className).toContain("justify-center");
  expect(overlay.className).toContain("pointer-events-none");
  expect(overlay.className).not.toContain("top-4");
});

async function typeInto(textarea: HTMLTextAreaElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

// 本体 #2289：再提出の相談内容は黙って切らず、超過を示して送信前に止め、直したらエラーを消す。
it("#2289: 再提出の相談内容は1000文字を超えても切らず、送信前に止める", async () => {
  const fetchSpy = vi.spyOn(globalThis, "fetch");
  const request = { id: "r1", question: "元の相談" } as unknown as ReviewRequest;
  await act(async () => root.render(<ResubmitForm request={request} token="t" onChange={() => {}} />));
  const textarea = container.querySelector("textarea")!;
  expect(textarea.hasAttribute("maxlength")).toBe(false);
  await typeInto(textarea, "あ".repeat(1001));
  expect(textarea.value).toHaveLength(1001);
  expect(container.textContent).toContain("1001/1000文字");
  expect(container.textContent).toContain("上限を1文字超えています");
  await act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  expect(container.textContent).toContain("相談内容は1000文字以内にしてください");
  expect(fetchSpy).not.toHaveBeenCalled();
  await typeInto(textarea, "あ".repeat(1000));
  expect(container.textContent).not.toContain("相談内容は1000文字以内にしてください");
});

it("#2289: コーチの差し戻し質問も1000文字超過は送信前に止める", async () => {
  const fetchSpy = vi.spyOn(globalThis, "fetch");
  await act(async () => root.render(<CoachInfoRequestForm requestID="r1" token="t" onSent={() => {}} />));
  const textarea = container.querySelector("textarea")!;
  expect(textarea.hasAttribute("maxlength")).toBe(false);
  await typeInto(textarea, "い".repeat(1001));
  await act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  expect(container.textContent).toContain("1000文字以内で書いてください");
  expect(fetchSpy).not.toHaveBeenCalled();
  await typeInto(textarea, "い".repeat(999));
  expect(container.textContent).not.toContain("1000文字以内で書いてください");
});
