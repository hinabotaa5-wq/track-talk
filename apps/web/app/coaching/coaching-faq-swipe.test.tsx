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
    touches: type === "touchend" || type === "touchcancel" ? [] : [point],
    changedTouches: [point],
  });
}

async function setup(startScrollLeft = 400) {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  const scroller = document.createElement("div");
  scroller.setAttribute("data-featured-scroller", "");
  Object.defineProperty(scroller, "clientWidth", { value: 400 });
  Object.defineProperty(scroller, "scrollWidth", { value: 1200 });
  scroller.scrollLeft = startScrollLeft;
  const scrollTo = vi.fn();
  scroller.scrollTo = scrollTo;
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
  const inner = area.firstElementChild as HTMLElement;
  return { root, container, area, inner, scroller, scrollTo };
}

it("FAQ上の左スワイプで次のコーチへ、右スワイプで前のコーチへ送る", async () => {
  const { root, area, scrollTo } = await setup();
  try {
    await act(async () => { area.dispatchEvent(touch("touchstart", 300, 100)); area.dispatchEvent(touch("touchend", 180, 105)); });
    expect(scrollTo).toHaveBeenLastCalledWith({ left: 800, behavior: "smooth" });
    await act(async () => { area.dispatchEvent(touch("touchstart", 100, 100)); area.dispatchEvent(touch("touchend", 230, 95)); });
    expect(scrollTo).toHaveBeenLastCalledWith({ left: 0, behavior: "smooth" });
    expect(scrollTo).toHaveBeenCalledTimes(2);
  } finally {
    await act(async () => root.unmount());
  }
});

it("指の横移動にFAQとスライダーが追従し、離すとFAQが戻る", async () => {
  const { root, area, inner, scroller } = await setup();
  try {
    await act(async () => { area.dispatchEvent(touch("touchstart", 300, 100)); });
    await act(async () => { area.dispatchEvent(touch("touchmove", 220, 104)); });
    // 左へ80px引くと FAQ も左へ80pxずれ、スライダーは右へ80px進む。
    expect(inner.style.transform).toBe("translateX(-80px)");
    expect(scroller.scrollLeft).toBe(480);
    expect(scroller.style.scrollSnapType).toBe("none");
    await act(async () => { area.dispatchEvent(touch("touchmove", 340, 102)); });
    expect(inner.style.transform).toBe("translateX(40px)");
    expect(scroller.scrollLeft).toBe(360);
    await act(async () => { area.dispatchEvent(touch("touchend", 340, 102)); });
    expect(inner.style.transform).toBe("translateX(0px)");
    expect(scroller.style.scrollSnapType).toBe("");
  } finally {
    await act(async () => root.unmount());
  }
});

it("先頭・最後のコーチでは端の抵抗が付いて引っ張れる", async () => {
  const first = await setup(0);
  try {
    await act(async () => { first.area.dispatchEvent(touch("touchstart", 100, 100)); });
    await act(async () => { first.area.dispatchEvent(touch("touchmove", 200, 100)); });
    // 右へ100px引いても抵抗で35pxまでしかずれない。スライダーは先頭のまま。
    expect(first.inner.style.transform).toBe("translateX(35px)");
    expect(first.scroller.scrollLeft).toBe(0);
    await act(async () => { first.area.dispatchEvent(touch("touchend", 200, 100)); });
    expect(first.scrollTo).toHaveBeenLastCalledWith({ left: 0, behavior: "smooth" });
  } finally {
    await act(async () => first.root.unmount());
  }
});

it("縦スクロールと小さい動きでは切り替えず、スワイプ直後のタップで開閉しない", async () => {
  const { root, container, area, inner, scrollTo } = await setup();
  try {
    await act(async () => {
      area.dispatchEvent(touch("touchstart", 200, 100));
      area.dispatchEvent(touch("touchmove", 195, 220));
      area.dispatchEvent(touch("touchend", 190, 320));
    });
    expect(inner.style.transform).not.toBe("translateX(-5px)");
    await act(async () => { area.dispatchEvent(touch("touchstart", 200, 100)); area.dispatchEvent(touch("touchend", 230, 100)); });
    // しきい値未満は元のコーチへ戻す。
    expect(scrollTo).toHaveBeenLastCalledWith({ left: 400, behavior: "smooth" });
    const summary = container.querySelector("summary")!;
    await act(async () => { area.dispatchEvent(touch("touchstart", 300, 100)); area.dispatchEvent(touch("touchend", 180, 100)); });
    await act(async () => { summary.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); });
    expect(container.querySelector("details")?.open).toBe(false);
  } finally {
    await act(async () => root.unmount());
  }
});
