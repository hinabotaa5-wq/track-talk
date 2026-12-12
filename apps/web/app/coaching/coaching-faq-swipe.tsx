"use client";

import { useRef, type ReactNode, type TouchEvent } from "react";

// よくある質問の上でも左右スワイプでコーチを切り替えられるようにする（運営者指示 2026-12-13）。
// FAQ 自体は初期 HTML に出すためスライドの外に置いたままにする。指を離したときだけ
// 切り替える形だと、FAQ が画面内にある間は何も動かずスワイプ感が無い（運営者指摘
// 2026-12-13）ため、横移動が支配的になったら FAQ 自体を指の移動量だけずらし、
// 特集スライドのスクローラ（data-featured-scroller）の scrollLeft も同じ量だけ同期させる。
// 離したら FAQ は元の位置へ戻し、スクローラは上部と同じスナップで隣のコーチへ送る。
// 縦方向は touch-pan-y で通常のページスクロールに任せる。
const swipeThreshold = 50;
// 横移動と判定するまでの遊び。これを超えて横が支配的なら指追従を始める。
const dragLockThreshold = 8;
// 先頭・最後のコーチでそれ以上進めない向きへ引いたときの抵抗（移動量の倍率）。
const edgeResistance = 0.35;

type DragState = {
  x: number;
  y: number;
  // 横・縦のどちらに倒れたか。未判定の間は null。
  axis: "horizontal" | "vertical" | null;
  scroller: HTMLElement | null;
  startScrollLeft: number;
};

export function CoachingFaqSwipe({ children }: { children: ReactNode }) {
  const area = useRef<HTMLDivElement>(null);
  const drag = useRef<DragState | null>(null);
  const swiped = useRef(false);

  function setOffset(px: number) {
    const el = area.current;
    if (!el) return;
    el.style.transition = "none";
    el.style.transform = `translateX(${px}px)`;
  }

  function resetOffset() {
    const el = area.current;
    if (!el) return;
    el.style.transition = "transform 200ms ease";
    el.style.transform = "translateX(0px)";
  }

  function onTouchStart(event: TouchEvent) {
    // 2本目の指が触れたらスワイプ判定を取り消す。
    if (event.touches.length !== 1) {
      if (drag.current?.scroller) drag.current.scroller.style.scrollSnapType = "";
      drag.current = null;
      resetOffset();
      return;
    }
    const touch = event.touches[0];
    const scroller = document.querySelector<HTMLElement>("[data-featured-scroller]");
    drag.current = {
      x: touch.clientX,
      y: touch.clientY,
      axis: null,
      scroller,
      startScrollLeft: scroller?.scrollLeft ?? 0,
    };
    swiped.current = false;
    if (area.current) area.current.style.transition = "none";
  }

  function onTouchMove(event: TouchEvent) {
    const state = drag.current;
    if (!state || event.touches.length !== 1) return;
    const touch = event.touches[0];
    const dx = touch.clientX - state.x;
    const dy = touch.clientY - state.y;
    if (state.axis === null) {
      if (Math.abs(dx) < dragLockThreshold && Math.abs(dy) < dragLockThreshold) return;
      state.axis = Math.abs(dx) > Math.abs(dy) ? "horizontal" : "vertical";
    }
    if (state.axis !== "horizontal") return;

    const scroller = state.scroller;
    // スナップが指追従の scrollLeft を引き戻さないよう、ドラッグ中だけ外す。
    if (scroller) scroller.style.scrollSnapType = "none";
    let offset = dx;
    if (scroller && scroller.clientWidth) {
      const maxScrollLeft = scroller.scrollWidth - scroller.clientWidth;
      const target = state.startScrollLeft - dx;
      // 端でそれ以上進めない向きは抵抗を付けて引っ張る感触にする。
      if (maxScrollLeft > 0 && (target < 0 || target > maxScrollLeft)) {
        const overflow = target < 0 ? -target : target - maxScrollLeft;
        offset = dx - Math.sign(dx) * overflow * (1 - edgeResistance);
      }
      scroller.scrollLeft = Math.min(Math.max(target, 0), Math.max(maxScrollLeft, 0));
    }
    setOffset(offset);
  }

  function finish(event: TouchEvent, cancelled: boolean) {
    const state = drag.current;
    drag.current = null;
    resetOffset();
    if (!state || state.axis === "vertical" || event.changedTouches.length !== 1) return;
    const touch = event.changedTouches[0];
    const dx = touch.clientX - state.x;
    const dy = touch.clientY - state.y;
    // move が来ない速いフリックでも、離した位置から横移動として判定する。
    if (state.axis === null && Math.abs(dx) <= Math.abs(dy)) return;
    // 横に引いた後のタップで FAQ の開閉が誤って切り替わらないようにする。
    if (Math.abs(dx) >= dragLockThreshold) swiped.current = true;
    const scroller = state.scroller;
    if (scroller) scroller.style.scrollSnapType = "";
    if (!scroller || !scroller.clientWidth) return;
    const width = scroller.clientWidth;
    const startIndex = Math.round(state.startScrollLeft / width);
    const maxIndex = Math.max(0, Math.round((scroller.scrollWidth - width) / width));
    // 左スワイプで次のコーチ、右スワイプで前のコーチ（上部のスライドと同じ向き）。
    // しきい値未満・キャンセル・縦が支配的なら元のコーチへ戻す。
    const step = !cancelled && Math.abs(dx) >= swipeThreshold && Math.abs(dx) > Math.abs(dy) * 1.5
      ? (dx < 0 ? 1 : -1)
      : 0;
    const nextIndex = Math.min(Math.max(startIndex + step, 0), maxIndex);
    if (typeof scroller.scrollTo === "function") {
      scroller.scrollTo({ left: nextIndex * width, behavior: "smooth" });
    } else if (typeof scroller.scrollBy === "function") {
      scroller.scrollBy({ left: nextIndex * width - scroller.scrollLeft, behavior: "smooth" });
    }
  }

  return (
    <div
      data-testid="coaching-faq-swipe"
      className="touch-pan-y overflow-x-clip"
      onTouchStart={onTouchStart}
      onTouchMove={onTouchMove}
      onTouchEnd={(event) => finish(event, false)}
      onTouchCancel={(event) => finish(event, true)}
      // スワイプ直後のタップで FAQ の開閉が誤って切り替わらないようにする。
      onClickCapture={(event) => {
        if (!swiped.current) return;
        swiped.current = false;
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      {/* 指追従でずらすのは内側。外側で横のはみ出しを切り、ページが横スクロールしないようにする。 */}
      <div ref={area}>{children}</div>
    </div>
  );
}
