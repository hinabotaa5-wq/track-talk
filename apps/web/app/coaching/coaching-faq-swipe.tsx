"use client";

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

// よくある質問の上でも左右スワイプでコーチを切り替えられるようにする（運営者指示 2026-12-13）。
// FAQ 自体は初期 HTML に出すため特集スライドの外に置いたままにする。
// 当初は手作りのタッチ転送だったが、追従・フリック・スナップ判定が上部と違い
// スワイプ感が揃わなかった（運営者指摘 2026-12-14）ため、FAQ 自体を上部と同じ
// 標準横スクローラ（snap-x snap-mandatory）にし、コーチ人数分複製したパネルを
// 並べて、特集スライドのスクローラ（data-featured-scroller）と scrollLeft を
// 双方向同期する。慣性・スナップ・端の抵抗はどちらもブラウザ標準のままになる。
// 縦スクロールと、スワイプ後のタップ誤作動防止も標準スクローラに任せる。

// scroll が途切れて静まったとみなすまでの間隔（上部スライドの slideSettleMs と同じ）。
const settleMs = 150;

type Source = "faq" | "featured";

export function CoachingFaqSwipe({ children }: { children: ReactNode }) {
  const faqScroller = useRef<HTMLDivElement>(null);
  const featuredScroller = useRef<HTMLElement | null>(null);
  const detachFeatured = useRef<(() => void) | null>(null);
  // 操作元と追従側。追従側は操作中だけスナップを外し、同期の scrollLeft 設定が
  // スナップに引き戻されないようにする。操作元のスナップは維持する。
  const source = useRef<Source | null>(null);
  const settleTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // 触れている指の数（側ごと）。特集スクローラが触れている最中に消えると
  // touchend が届かないため、差し替え時にその側だけ数え直せるよう分けて持つ。
  const touching = useRef<Record<Source, number>>({ faq: 0, featured: 0 });
  // 自分が同期で設定した scrollLeft の期待値。その反響 scroll を操作元判定に使わない。
  const expected = useRef(new Map<HTMLElement, number>());
  // details の開閉状態。複製が増えたときに新しい複製へ引き継ぐ。
  const openStates = useRef<boolean[]>([]);
  const [panelCount, setPanelCount] = useState(1);
  const panelCountRef = useRef(1);
  const [current, setCurrent] = useState(0);
  const currentRef = useRef(0);

  function elementOf(kind: Source): HTMLElement | null {
    return kind === "faq" ? faqScroller.current : featuredScroller.current;
  }

  function updateCurrent() {
    const faq = faqScroller.current;
    if (!faq || !faq.clientWidth) return;
    const index = Math.min(
      Math.max(Math.round(faq.scrollLeft / faq.clientWidth), 0),
      panelCountRef.current - 1,
    );
    if (index !== currentRef.current) {
      currentRef.current = index;
      setCurrent(index);
    }
  }

  // 同期で scrollLeft を設定する。反響 scroll と区別できるよう期待値を覚える。
  function setScrollLeft(el: HTMLElement, value: number) {
    const max = Math.max(el.scrollWidth - el.clientWidth, 0);
    const target = Math.min(Math.max(value, 0), max);
    expected.current.set(el, target);
    if (Math.abs(el.scrollLeft - target) > 0.5) el.scrollLeft = target;
  }

  // 操作元の位置へ追従側を合わせる（幅は原則同一だが比で換算する）。
  function syncFollower(kind: Source) {
    const from = elementOf(kind);
    const to = elementOf(kind === "faq" ? "featured" : "faq");
    if (!from || !to || !from.clientWidth || !to.clientWidth) return;
    setScrollLeft(to, (from.scrollLeft * to.clientWidth) / from.clientWidth);
  }

  function alignFaqToFeatured() {
    const featured = featuredScroller.current;
    const faq = faqScroller.current;
    if (!featured || !faq || !featured.clientWidth || !faq.clientWidth) return;
    setScrollLeft(faq, (featured.scrollLeft * faq.clientWidth) / featured.clientWidth);
    updateCurrent();
  }

  function claim(kind: Source) {
    if (source.current === kind) return;
    source.current = kind;
    const from = elementOf(kind);
    const to = elementOf(kind === "faq" ? "featured" : "faq");
    if (from) from.style.scrollSnapType = "";
    if (to) to.style.scrollSnapType = "none";
  }

  function scheduleSettle() {
    if (settleTimer.current) clearTimeout(settleTimer.current);
    settleTimer.current = setTimeout(settle, settleMs);
  }

  function settle() {
    settleTimer.current = null;
    // 指が触れている間は静まったとみなさない（保持中にスナップを戻すと引き戻される）。
    if (touching.current.faq + touching.current.featured > 0) {
      scheduleSettle();
      return;
    }
    const kind = source.current;
    // 最終位置へ正確に合わせてから、両方のスナップを戻す。
    if (kind) syncFollower(kind);
    for (const el of [faqScroller.current, featuredScroller.current]) {
      if (el) el.style.scrollSnapType = "";
    }
    source.current = null;
    updateCurrent();
  }

  function onScroll(kind: Source) {
    const el = elementOf(kind);
    if (!el) return;
    const echo = expected.current.get(el);
    if (echo !== undefined) {
      expected.current.delete(el);
      // 自分が同期で設定した位置の反響なら、操作元は切り替えない。
      if (Math.abs(el.scrollLeft - echo) <= 1) {
        updateCurrent();
        return;
      }
    }
    // ドット・矢印の smooth スクロール等、同期の反響でない scroll はその側が操作元。
    claim(kind);
    syncFollower(kind);
    updateCurrent();
    scheduleSettle();
  }

  function onTouchStart(kind: Source) {
    touching.current[kind] += 1;
    // 操作中に反対側を触ったら操作元を切り替える（smooth スクロール中の割り込み含む）。
    claim(kind);
  }

  function onTouchEnd(kind: Source) {
    touching.current[kind] = Math.max(touching.current[kind] - 1, 0);
    scheduleSettle();
  }

  function onInteract(kind: Source) {
    claim(kind);
    scheduleSettle();
  }

  // 特集スクローラの出現・差し替え・消滅と人数変化を監視する。
  useEffect(() => {
    const countOf = (el: HTMLElement) =>
      el.clientWidth ? Math.max(1, Math.round(el.scrollWidth / el.clientWidth)) : 1;

    const resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(() => {
            const featured = featuredScroller.current;
            if (featured) {
              const count = countOf(featured);
              if (count !== panelCountRef.current) {
                panelCountRef.current = count;
                setPanelCount(count);
              }
            }
            // 幅が変わっても、操作中でなければ位置を合わせ直す。
            if (!source.current) alignFaqToFeatured();
          })
        : null;
    if (faqScroller.current) resizeObserver?.observe(faqScroller.current);

    const attach = (el: HTMLElement) => {
      const scroll = () => onScroll("featured");
      const touchStart = () => onTouchStart("featured");
      const touchEnd = () => onTouchEnd("featured");
      const interact = () => onInteract("featured");
      el.addEventListener("scroll", scroll, { passive: true });
      el.addEventListener("touchstart", touchStart, { passive: true });
      el.addEventListener("touchend", touchEnd, { passive: true });
      el.addEventListener("touchcancel", touchEnd, { passive: true });
      el.addEventListener("pointerdown", interact);
      el.addEventListener("wheel", interact, { passive: true });
      el.addEventListener("keydown", interact);
      detachFeatured.current = () => {
        el.removeEventListener("scroll", scroll);
        el.removeEventListener("touchstart", touchStart);
        el.removeEventListener("touchend", touchEnd);
        el.removeEventListener("touchcancel", touchEnd);
        el.removeEventListener("pointerdown", interact);
        el.removeEventListener("wheel", interact);
        el.removeEventListener("keydown", interact);
        el.style.scrollSnapType = "";
      };
    };

    const check = () => {
      const found = document.querySelector<HTMLElement>("[data-featured-scroller]");
      if (found !== featuredScroller.current) {
        detachFeatured.current?.();
        detachFeatured.current = null;
        if (featuredScroller.current) {
          resizeObserver?.unobserve(featuredScroller.current);
          expected.current.delete(featuredScroller.current);
        }
        // 消えた要素への touchend は届かないことがあるため、指の数を数え直す。
        touching.current.featured = 0;
        featuredScroller.current = found;
        if (found) {
          attach(found);
          resizeObserver?.observe(found);
          // FAQ 操作中に差し替わったら、新しい追従側のスナップも外しておく。
          if (source.current === "faq") found.style.scrollSnapType = "none";
        } else if (source.current === "featured") {
          // 同期先が消えたら操作元を解き、FAQ のスナップを戻す。
          source.current = null;
          if (faqScroller.current) faqScroller.current.style.scrollSnapType = "";
        }
      }
      const count = found ? countOf(found) : 1;
      if (count !== panelCountRef.current) {
        panelCountRef.current = count;
        setPanelCount(count);
      }
      if (found && !source.current) alignFaqToFeatured();
    };

    check();
    const observer = new MutationObserver(check);
    observer.observe(document.body, { childList: true, subtree: true });
    const faq = faqScroller.current;
    return () => {
      observer.disconnect();
      resizeObserver?.disconnect();
      detachFeatured.current?.();
      detachFeatured.current = null;
      if (settleTimer.current) clearTimeout(settleTimer.current);
      if (faq) faq.style.scrollSnapType = "";
    };
    // ハンドラは ref と setState だけを使うため、初回登録のままでよい。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 複製の整合を描画前に取る。FAQ はサーバーコンポーネントのため、children へ
  // cloneElement で prop を渡してもクライアント側では効かない。見出し id の
  // 一意化（aria-labelledby の追随含む）と details 開閉の引き継ぎはここで行う。
  useLayoutEffect(() => {
    const faq = faqScroller.current;
    if (!faq) return;
    [...faq.children].forEach((panel, i) => {
      const headingId = i === 0 ? "coaching-faq" : `coaching-faq-${i + 1}`;
      const heading = panel.querySelector("h2");
      if (heading && heading.id !== headingId) heading.id = headingId;
      const section = panel.querySelector("section");
      if (section && section.getAttribute("aria-labelledby") !== headingId) {
        section.setAttribute("aria-labelledby", headingId);
      }
      panel.querySelectorAll("details").forEach((details, j) => {
        const open = openStates.current[j] ?? false;
        if (details.open !== open) details.open = open;
      });
    });
  });

  // 人数が変わったら描画前に位置合わせをする。人数が減って表示中 index が
  // 範囲外になったら、残ったパネルが inert のままにならないよう詰める。
  useLayoutEffect(() => {
    if (currentRef.current > panelCount - 1) {
      currentRef.current = panelCount - 1;
      setCurrent(panelCount - 1);
    }
    alignFaqToFeatured();
    // alignFaqToFeatured は ref だけを使う。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [panelCount]);

  // details の開閉を全複製で同期する。プログラム設定で発火する toggle は
  // 同値チェックで止まるため無限ループしない。toggle はバブルしない環境があるため
  // キャプチャで捕捉する（下の effect で登録）。
  function onToggleCapture(event: Event) {
    const details = event.target as HTMLElement;
    if (details.tagName !== "DETAILS") return;
    const faq = faqScroller.current;
    if (!faq) return;
    const panels = [...faq.children];
    const panel = panels.find((node) => node.contains(details));
    if (!panel) return;
    const index = [...panel.querySelectorAll("details")].indexOf(details as HTMLDetailsElement);
    if (index < 0) return;
    const open = (details as HTMLDetailsElement).open;
    openStates.current[index] = open;
    for (const node of panels) {
      const other = node.querySelectorAll("details")[index];
      if (other && other.open !== open) other.open = open;
    }
  }

  useEffect(() => {
    const faq = faqScroller.current;
    if (!faq) return;
    faq.addEventListener("toggle", onToggleCapture, true);
    return () => faq.removeEventListener("toggle", onToggleCapture, true);
  }, []);

  // 人数が減った直後の描画でも、残ったパネルが inert にならないよう範囲内に詰める。
  const effectiveCurrent = Math.min(current, panelCount - 1);

  return (
    <div data-testid="coaching-faq-swipe" className="mx-auto max-w-md">
      <div
        ref={faqScroller}
        data-testid="coaching-faq-scroller"
        onScroll={() => onScroll("faq")}
        onTouchStart={() => onTouchStart("faq")}
        onTouchEnd={() => onTouchEnd("faq")}
        onTouchCancel={() => onTouchEnd("faq")}
        onPointerDown={() => onInteract("faq")}
        onWheel={() => onInteract("faq")}
        onKeyDown={() => onInteract("faq")}
        // 上部スライドと同じクラス構成（featured-coach-view.tsx）。隣パネルの縁が
        // 覗かないようパネル左右に透明の余白を置き、その分だけ領域を外へ広げる。
        className="-mx-0.5 flex snap-x snap-mandatory items-start overflow-x-auto overflow-y-hidden overscroll-x-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        {Array.from({ length: panelCount }, (_, i) => (
          <div
            key={i}
            data-testid="coaching-faq-panel"
            aria-hidden={i !== effectiveCurrent}
            inert={i !== effectiveCurrent}
            className="px-0.5 overflow-x-clip w-full shrink-0 snap-start snap-always"
          >
            {children}
          </div>
        ))}
      </div>
    </div>
  );
}
