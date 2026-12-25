/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { VideoFileInput } from "./video-file-input";

// 本体 #2280：動画選択欄の無言消失・無言拒否をなくす共通部品。
let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.useRealTimers();
});

async function render(onPick: (file: File) => void | Promise<void>, error: string | null = null) {
  await act(async () => root.render(<VideoFileInput label="動画を追加する" error={error} onPick={onPick} />));
  return container.querySelector('input[type="file"]') as HTMLInputElement;
}

function pick(input: HTMLInputElement, file: File) {
  Object.defineProperty(input, "files", { configurable: true, value: [file] });
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

it("選ぶ前にトリミング案内を出し、理由は入力欄の直下に出る", async () => {
  await render(vi.fn(), "run.mp4：動画は60秒以内にしてください");
  expect(container.textContent).toContain("60秒以内にトリミングしてから選んでください");
  const alert = container.querySelector('[role="alert"]');
  expect(alert?.textContent).toContain("60秒以内にしてください");
});

it("ボタンを押すと受け取り中表示が出て、確認が終わると消える", async () => {
  let finish!: () => void;
  const onPick = vi.fn(() => new Promise<void>((resolve) => { finish = resolve; }));
  const input = await render(onPick);
  await act(async () => { input.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  expect(container.textContent).not.toContain("動画を受け取っています");
  await act(async () => { pick(input, new File(["x"], "run.mp4", { type: "video/mp4" })); });
  expect(onPick).toHaveBeenCalledTimes(1);
  // 親の確認（長さ・容量・形式）が終わるまでは受け取り中表示を保つ。
  expect(container.textContent).toContain("動画を受け取っています");
  await act(async () => { finish(); });
  expect(container.textContent).not.toContain("動画を受け取っています");
});

it("選ばずに閉じたらその旨を出し、既存の選択は消さない", async () => {
  const onPick = vi.fn();
  const input = await render(onPick);
  await act(async () => { input.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => { input.dispatchEvent(new Event("cancel", { bubbles: true })); });
  expect(container.textContent).toContain("動画は選ばれませんでした");
  expect(container.textContent).not.toContain("動画を受け取っています");
  expect(onPick).not.toHaveBeenCalled();
});

it("同じファイルの選び直しでも再度 onPick が呼ばれる", async () => {
  const onPick = vi.fn();
  const input = await render(onPick);
  const file = new File(["x"], "run.mp4", { type: "video/mp4" });
  await act(async () => { pick(input, file); });
  await act(async () => { pick(input, file); });
  expect(onPick).toHaveBeenCalledTimes(2);
  expect(input.value).toBe("");
});
