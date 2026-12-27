// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ZoomableVideo } from "./zoomable-video";

let div: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  div = document.createElement("div");
  root = createRoot(div);
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
});

async function render(src: string) {
  await act(async () => root.render(<ZoomableVideo src={src} />));
  return div.querySelector("video")!;
}

it("動画の差し替えでのみ再生エラーを解除する", async () => {
  const video = await render("a.mp4");
  await act(async () => { video.dispatchEvent(new Event("error")); });
  expect(div.querySelector('[role="alert"]')).not.toBeNull();
  await render("a.mp4");
  expect(div.querySelector('[role="alert"]')).not.toBeNull();
  await render("b.mp4");
  expect(div.querySelector('[role="alert"]')).toBeNull();
});

async function zoom(video: HTMLVideoElement) {
  await act(async () => {
    for (const [type, x] of [["touchstart", 10], ["touchmove", 20]] as const) {
      const touches = [{ clientX: 0, clientY: 0 }, { clientX: x, clientY: 0 }];
      video.dispatchEvent(Object.assign(new Event(type, { bubbles: true }), { touches }));
    }
  });
}

it("差し替えで拡大・再生状態・操作表示を初期化する", async () => {
  const video = await render("a.mp4");
  await zoom(video);
  await act(async () => {
    video.dispatchEvent(new Event("play"));
    video.click();
  });
  expect((await render("a.mp4")).style.transform).toContain("scale(2)");
  expect(div.querySelector('[aria-label="一時停止"]')).not.toBeNull();
  const next = await render("b.mp4");
  expect(next.style.transform).toContain("scale(1)");
  expect(next.controls).toBe(true);
  await zoom(next);
  expect(div.querySelectorAll("button")).toHaveLength(1);
  await act(async () => next.click());
  expect(div.querySelector('[aria-label="再生"]')).not.toBeNull();
});
