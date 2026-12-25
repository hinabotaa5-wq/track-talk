/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SelectedVideoPreview } from "./selected-video-preview";

// 本体 #2089：選んだ動画の小さい再生表示。表示するのはブラウザ生成の
// blob: URL だけで、属性へ入れる前にメタ文字を潰す（CodeQL js/xss-through-dom）。
let container: HTMLDivElement;
let root: Root;
const originalCreate = URL.createObjectURL;
const originalRevoke = URL.revokeObjectURL;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  Object.defineProperty(URL, "createObjectURL", { configurable: true, value: originalCreate });
  Object.defineProperty(URL, "revokeObjectURL", { configurable: true, value: originalRevoke });
});

async function render(objectUrl: string) {
  const revoke = vi.fn();
  Object.defineProperty(URL, "createObjectURL", { configurable: true, value: vi.fn(() => objectUrl) });
  Object.defineProperty(URL, "revokeObjectURL", { configurable: true, value: revoke });
  await act(async () => root.render(<SelectedVideoPreview file={new File(["x"], "run.mp4", { type: "video/mp4" })} />));
  return revoke;
}

it("blob: URL を再生できる表示にし、ファイル名を添える", async () => {
  await render("blob:https://example.test/abc-123");
  const video = container.querySelector("video")!;
  expect(video).not.toBeNull();
  expect(video.controls).toBe(true);
  expect(video.getAttribute("src")).toBe("blob:https://example.test/abc-123#t=0.1");
  expect(container.textContent).toContain("run.mp4");
});

it("blob: でない値は表示せず解放し、ファイル名だけ残す", async () => {
  const revoke = await render("javascript:alert(1)");
  expect(container.querySelector("video")).toBeNull();
  expect(revoke).toHaveBeenCalledWith("javascript:alert(1)");
  expect(container.textContent).toContain("run.mp4");
});

it("blob: URL にメタ文字が混ざっても属性値として潰して出す", async () => {
  await render('blob:https://example.test/"><svg>');
  const src = container.querySelector("video")!.getAttribute("src")!;
  expect(src).not.toContain('"');
  expect(src).not.toContain("<");
  expect(src).not.toContain(">");
  expect(src.startsWith("blob:")).toBe(true);
});
