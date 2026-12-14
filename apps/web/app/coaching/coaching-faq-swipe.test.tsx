/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { CoachingFaqSwipe } from "./coaching-faq-swipe";

afterEach(() => {
  document.body.innerHTML = "";
  vi.useRealTimers();
  vi.restoreAllMocks();
});

// CoachingFaq の代役。本物と同じく見出し id は固定で、複製時の付け替えは
// CoachingFaqSwipe 側が行う。
function FaqStub() {
  return (
    <section aria-labelledby="coaching-faq" data-coaching-faq="">
      <h2 id="coaching-faq">よくある質問</h2>
      <details>
        <summary>質問1</summary>
        <p>説明1</p>
      </details>
      <details>
        <summary>質問2</summary>
        <p>説明2</p>
      </details>
    </section>
  );
}

function makeScroller(width: number, scrollWidth: number, scrollLeft = 0) {
  const el = document.createElement("div");
  Object.defineProperty(el, "clientWidth", { value: width, configurable: true });
  Object.defineProperty(el, "scrollWidth", { value: scrollWidth, configurable: true });
  el.scrollLeft = scrollLeft;
  return el;
}

async function setup(featured: HTMLElement | null) {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  if (featured) {
    featured.setAttribute("data-featured-scroller", "");
    document.body.appendChild(featured);
  }
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root: Root = createRoot(container);
  await act(async () =>
    root.render(
      <CoachingFaqSwipe>
        <FaqStub />
      </CoachingFaqSwipe>,
    ),
  );
  const scroller = container.querySelector<HTMLElement>("[data-testid='coaching-faq-scroller']")!;
  // jsdom はレイアウトしないため、FAQ 側の幅を上部と揃えて与える。
  const width = featured?.clientWidth ?? 400;
  Object.defineProperty(scroller, "clientWidth", { value: width, configurable: true });
  Object.defineProperty(scroller, "scrollWidth", {
    get: () => width * scroller.children.length,
    configurable: true,
  });
  const panels = () => [...container.querySelectorAll<HTMLElement>("[data-testid='coaching-faq-panel']")];
  // 幅を与えたあと、監視の再確認で位置合わせを走らせる（実ブラウザでは初回から幅がある）。
  await act(async () => {
    const dummy = document.createElement("div");
    document.body.appendChild(dummy);
    dummy.remove();
    await Promise.resolve();
  });
  return { root, container, scroller, panels };
}

async function fire(el: HTMLElement, type: string) {
  await act(async () => {
    el.dispatchEvent(new Event(type, { bubbles: true }));
  });
}

async function scrollTo(el: HTMLElement, left: number) {
  el.scrollLeft = left;
  await fire(el, "scroll");
}

it("上部スクローラが無い間は FAQ 1枚だけ出す", async () => {
  const { root, panels } = await setup(null);
  try {
    expect(panels()).toHaveLength(1);
    expect(panels()[0].getAttribute("aria-hidden")).toBe("false");
    expect(panels()[0].hasAttribute("inert")).toBe(false);
  } finally {
    await act(async () => root.unmount());
  }
});

it("上部の人数分だけ複製し、見出し id を一意にし、非表示パネルを inert にする", async () => {
  const featured = makeScroller(400, 1200, 400);
  const { root, container, scroller, panels } = await setup(featured);
  try {
    expect(panels()).toHaveLength(3);
    // 人数が増えた直後に上部の位置（2人目）へ合っている。
    expect(scroller.scrollLeft).toBe(400);
    const ids = [...container.querySelectorAll("h2")].map((node) => node.id);
    expect(ids).toEqual(["coaching-faq", "coaching-faq-2", "coaching-faq-3"]);
    const labelledBy = [...container.querySelectorAll("section")].map((node) =>
      node.getAttribute("aria-labelledby"),
    );
    expect(labelledBy).toEqual(ids);
    expect(panels().map((panel) => panel.getAttribute("aria-hidden"))).toEqual(["true", "false", "true"]);
    expect(panels().map((panel) => panel.hasAttribute("inert"))).toEqual([true, false, true]);
    // 上部と同じ標準スクローラ構成になっている。
    expect(scroller.className).toContain("snap-x");
    expect(scroller.className).toContain("snap-mandatory");
    expect(scroller.className).toContain("overflow-x-auto");
    expect(panels()[0].className).toContain("snap-always");
  } finally {
    await act(async () => root.unmount());
  }
});

it("FAQ のスクロールが上部へ同期し、操作中は上部のスナップだけ外れて静まると戻る", async () => {
  vi.useFakeTimers();
  const featured = makeScroller(400, 1200);
  const { root, scroller } = await setup(featured);
  try {
    await scrollTo(scroller, 400);
    expect(featured.scrollLeft).toBe(400);
    expect(featured.style.scrollSnapType).toBe("none");
    expect(scroller.style.scrollSnapType).toBe("");
    // 同期の反響 scroll で操作元が上部へ反転しない。
    await fire(featured, "scroll");
    await scrollTo(scroller, 800);
    expect(featured.scrollLeft).toBe(800);
    expect(featured.style.scrollSnapType).toBe("none");
    // scroll が150ms途切れたら静まったとみなし、スナップを戻して最終位置へ合わせる。
    await act(async () => {
      vi.advanceTimersByTime(149);
    });
    expect(featured.style.scrollSnapType).toBe("none");
    await act(async () => {
      vi.advanceTimersByTime(1);
    });
    expect(featured.style.scrollSnapType).toBe("");
    expect(scroller.style.scrollSnapType).toBe("");
    expect(featured.scrollLeft).toBe(800);
  } finally {
    await act(async () => root.unmount());
  }
});

it("上部のプログラムスクロール（ドット・矢印）が FAQ へ同期し、反響で反転しない", async () => {
  vi.useFakeTimers();
  const featured = makeScroller(400, 1200);
  const { root, scroller, panels } = await setup(featured);
  try {
    await scrollTo(featured, 800);
    expect(scroller.scrollLeft).toBe(800);
    expect(scroller.style.scrollSnapType).toBe("none");
    expect(featured.style.scrollSnapType).toBe("");
    expect(panels().map((panel) => panel.getAttribute("aria-hidden"))).toEqual(["true", "true", "false"]);
    // FAQ 側の反響 scroll のあとも操作元は上部のまま。
    await fire(scroller, "scroll");
    await scrollTo(featured, 400);
    expect(scroller.scrollLeft).toBe(400);
    expect(scroller.style.scrollSnapType).toBe("none");
    await act(async () => {
      vi.advanceTimersByTime(150);
    });
    expect(scroller.style.scrollSnapType).toBe("");
    expect(featured.style.scrollSnapType).toBe("");
    expect(scroller.scrollLeft).toBe(400);
  } finally {
    await act(async () => root.unmount());
  }
});

it("指が触れている間は静まったとみなさず、離してからスナップを戻す", async () => {
  vi.useFakeTimers();
  const featured = makeScroller(400, 1200);
  const { root, scroller } = await setup(featured);
  try {
    await fire(scroller, "touchstart");
    await scrollTo(scroller, 200);
    expect(featured.style.scrollSnapType).toBe("none");
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(featured.style.scrollSnapType).toBe("none");
    await fire(scroller, "touchend");
    await act(async () => {
      vi.advanceTimersByTime(150);
    });
    expect(featured.style.scrollSnapType).toBe("");
    expect(featured.scrollLeft).toBe(200);
  } finally {
    await act(async () => root.unmount());
  }
});

it("操作中に反対側を触ると操作元が切り替わる", async () => {
  vi.useFakeTimers();
  const featured = makeScroller(400, 1200);
  const { root, scroller } = await setup(featured);
  try {
    await fire(scroller, "touchstart");
    await scrollTo(scroller, 400);
    expect(featured.style.scrollSnapType).toBe("none");
    await fire(scroller, "touchend");
    // 上部を触ると操作元が上部へ移り、FAQ 側のスナップが外れる。
    await fire(featured, "touchstart");
    expect(scroller.style.scrollSnapType).toBe("none");
    expect(featured.style.scrollSnapType).toBe("");
    await scrollTo(featured, 800);
    expect(scroller.scrollLeft).toBe(800);
    await fire(featured, "touchend");
    await act(async () => {
      vi.advanceTimersByTime(150);
    });
    expect(scroller.style.scrollSnapType).toBe("");
    expect(featured.style.scrollSnapType).toBe("");
  } finally {
    await act(async () => root.unmount());
  }
});

it("details の開閉が複製間で同期する", async () => {
  const featured = makeScroller(400, 1200);
  const { root, container } = await setup(featured);
  try {
    const firstPanelDetails = container.querySelectorAll("[data-testid='coaching-faq-panel']")[0]
      .querySelectorAll("details");
    await act(async () => {
      firstPanelDetails[1].open = true;
      firstPanelDetails[1].dispatchEvent(new Event("toggle", { bubbles: true }));
    });
    const all = [...container.querySelectorAll("details")];
    expect(all.map((node) => node.open)).toEqual([false, true, false, true, false, true]);
    // 閉じる向きも同期する。
    const thirdPanelDetails = container.querySelectorAll("[data-testid='coaching-faq-panel']")[2]
      .querySelectorAll("details");
    await act(async () => {
      thirdPanelDetails[1].open = false;
      thirdPanelDetails[1].dispatchEvent(new Event("toggle", { bubbles: true }));
    });
    expect([...container.querySelectorAll("details")].map((node) => node.open)).toEqual([
      false, false, false, false, false, false,
    ]);
  } finally {
    await act(async () => root.unmount());
  }
});

it("人数が増えたらパネルが増え、開閉状態と位置を引き継ぐ", async () => {
  const featured = makeScroller(400, 800, 400);
  const { root, container, scroller, panels } = await setup(featured);
  try {
    expect(panels()).toHaveLength(2);
    expect(scroller.scrollLeft).toBe(400);
    const details = container.querySelector("details")!;
    await act(async () => {
      details.open = true;
      details.dispatchEvent(new Event("toggle", { bubbles: true }));
    });
    // 上部の人数が2人から3人へ増えた状態を再現する。
    Object.defineProperty(featured, "scrollWidth", { value: 1200, configurable: true });
    await act(async () => {
      featured.appendChild(document.createElement("div"));
      // MutationObserver の通知を待つ。
      await Promise.resolve();
    });
    expect(panels()).toHaveLength(3);
    expect(scroller.scrollLeft).toBe(400);
    const firstOfEach = panels().map((panel) => panel.querySelector("details")!.open);
    expect(firstOfEach).toEqual([true, true, true]);
  } finally {
    await act(async () => root.unmount());
  }
});

it("上部が消えたら1枚に戻る", async () => {
  const featured = makeScroller(400, 1200);
  const { root, panels } = await setup(featured);
  try {
    expect(panels()).toHaveLength(3);
    await act(async () => {
      featured.remove();
      await Promise.resolve();
    });
    expect(panels()).toHaveLength(1);
  } finally {
    await act(async () => root.unmount());
  }
});

it("最後のパネル表示中に上部が消えても、残った1枚が inert にならない", async () => {
  const featured = makeScroller(400, 1200);
  const { root, scroller, panels } = await setup(featured);
  try {
    await scrollTo(scroller, 800);
    expect(panels().map((panel) => panel.hasAttribute("inert"))).toEqual([true, true, false]);
    await act(async () => {
      featured.remove();
      await Promise.resolve();
    });
    expect(panels()).toHaveLength(1);
    expect(panels()[0].getAttribute("aria-hidden")).toBe("false");
    expect(panels()[0].hasAttribute("inert")).toBe(false);
  } finally {
    await act(async () => root.unmount());
  }
});

it("上部に触れている最中に上部が消えても、その後の FAQ 操作でスナップが戻る", async () => {
  vi.useFakeTimers();
  const featured = makeScroller(400, 1200);
  const { root, scroller } = await setup(featured);
  try {
    // 上部に触れたまま（touchend が届かないまま）上部が消える。
    await fire(featured, "touchstart");
    await act(async () => {
      featured.remove();
      await Promise.resolve();
    });
    // 上部が戻ってきたら、FAQ 操作の静まりで両方のスナップが復帰する。
    document.body.appendChild(featured);
    await act(async () => {
      await Promise.resolve();
    });
    await fire(scroller, "touchstart");
    await scrollTo(scroller, 400);
    expect(featured.style.scrollSnapType).toBe("none");
    await fire(scroller, "touchend");
    await act(async () => {
      vi.advanceTimersByTime(150);
    });
    expect(featured.style.scrollSnapType).toBe("");
    expect(scroller.style.scrollSnapType).toBe("");
  } finally {
    await act(async () => root.unmount());
  }
});
