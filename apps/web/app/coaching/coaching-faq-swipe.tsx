"use client";

import { useRef, type ReactNode, type TouchEvent } from "react";

// よくある質問の上でも左右スワイプでコーチを切り替えられるようにする（運営者指示 2026-12-13）。
// FAQ 自体は初期 HTML に出すためスライドの外に置いたまま、横スワイプだけを特集スライドの
// スクローラ（data-featured-scroller）へ転送し、上部と同じスクロールスナップで切り替える。
// 縦方向は touch-pan-y で通常のページスクロールに任せ、横が支配的なときだけ切り替える。
const swipeThreshold = 50;

export function CoachingFaqSwipe({ children }: { children: ReactNode }) {
  const start = useRef<{ x: number; y: number } | null>(null);
  const swiped = useRef(false);

  function onTouchStart(event: TouchEvent) {
    // 2本目の指が触れたらスワイプ判定を取り消す。
    if (event.touches.length !== 1) {
      start.current = null;
      return;
    }
    const touch = event.touches[0];
    start.current = { x: touch.clientX, y: touch.clientY };
    swiped.current = false;
  }

  function onTouchEnd(event: TouchEvent) {
    const from = start.current;
    start.current = null;
    if (!from || event.changedTouches.length !== 1) return;
    const touch = event.changedTouches[0];
    const dx = touch.clientX - from.x;
    const dy = touch.clientY - from.y;
    if (Math.abs(dx) < swipeThreshold || Math.abs(dx) <= Math.abs(dy) * 1.5) return;
    const scroller = document.querySelector<HTMLElement>("[data-featured-scroller]");
    if (!scroller || !scroller.clientWidth || typeof scroller.scrollBy !== "function") return;
    swiped.current = true;
    // 左スワイプで次のコーチ、右スワイプで前のコーチ（上部のスライドと同じ向き）。
    scroller.scrollBy({ left: dx < 0 ? scroller.clientWidth : -scroller.clientWidth, behavior: "smooth" });
  }

  return (
    <div
      data-testid="coaching-faq-swipe"
      className="touch-pan-y"
      onTouchStart={onTouchStart}
      onTouchEnd={onTouchEnd}
      onTouchCancel={() => { start.current = null; }}
      // スワイプ直後のタップで FAQ の開閉が誤って切り替わらないようにする。
      onClickCapture={(event) => {
        if (!swiped.current) return;
        swiped.current = false;
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      {children}
    </div>
  );
}
