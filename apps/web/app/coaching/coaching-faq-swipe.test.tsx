/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { CoachingFaqSwipe } from "./coaching-faq-swipe";

afterEach(() => { document.body.innerHTML = ""; vi.restoreAllMocks(); });

function touch(type: string, x: number, y: number) {
  const point = { clientX: x, clientY: y } as Touch;
  return new TouchEvent(type, {
    bubbles: true,
    touches: type === "touchend" ? [] : [point],
    changedTouches: [point],
  });
}

async function setup() {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const scroller = document.createElement("div");
  scroller.setAttribute("data-featured-scroller", "");
  Object.defineProperty(scroller, "clientWidth", { value: 400 });
  const scrollBy = vi.fn();
  scroller.scrollBy = scrollBy;
  document.body.appendChild(scroller);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(
    <CoachingFaqSwipe>
      <details><summary>質問</summary><p>説明</p></details>
    </CoachingFaqSwipe>,
  ));
  const area = container.querySelector("[data-testid='coaching-faq-swipe']")!;
  return { root, container, area, scrollBy };
}

it("FAQ上の左スワイプで次のコーチへ、右スワイプで前のコーチへ送る", async () => {
  const { root, area, scrollBy } = await setup();
  try {
    await act(async () => { area.dispatchEvent(touch("touchstart", 300, 100)); area.dispatchEvent(touch("touchend", 180, 105)); });
    expect(scrollBy).toHaveBeenLastCalledWith({ left: 400, behavior: "smooth" });
    await act(async () => { area.dispatchEvent(touch("touchstart", 100, 100)); area.dispatchEvent(touch("touchend", 230, 95)); });
    expect(scrollBy).toHaveBeenLastCalledWith({ left: -400, behavior: "smooth" });
    expect(scrollBy).toHaveBeenCalledTimes(2);
  } finally {
    await act(async () => root.unmount());
  }
});

it("縦スクロールと小さい動きでは切り替えず、スワイプ直後のタップで開閉しない", async () => {
  const { root, container, area, scrollBy } = await setup();
  try {
    await act(async () => { area.dispatchEvent(touch("touchstart", 200, 100)); area.dispatchEvent(touch("touchend", 190, 320)); });
    await act(async () => { area.dispatchEvent(touch("touchstart", 200, 100)); area.dispatchEvent(touch("touchend", 230, 100)); });
    expect(scrollBy).not.toHaveBeenCalled();
    const summary = container.querySelector("summary")!;
    await act(async () => { area.dispatchEvent(touch("touchstart", 300, 100)); area.dispatchEvent(touch("touchend", 180, 100)); });
    expect(scrollBy).toHaveBeenCalledTimes(1);
    await act(async () => { summary.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); });
    expect(container.querySelector("details")?.open).toBe(false);
  } finally {
    await act(async () => root.unmount());
  }
});
