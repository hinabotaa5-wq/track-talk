"use client";

import { useEffect } from "react";
import { usePathname } from "next/navigation";

// 規約系ページのアンカー（プライバシーポリシー第7条など）は、遷移直後の
// 描画・フォント確定前にブラウザ／Next がスクロール位置を決めるため、確定後の
// レイアウトとずれて見出しではなく途中に着地することがある（#2551 修正7）。
// 描画が落ち着くまで数回、見出し位置へ補正する。利用者が自分でスクロール
// し始めたら補正をやめる。
const anchorPaths = new Set(["/privacy", "/terms", "/guidelines", "/contact"]);

export function shouldCorrectHashScroll(pathname: string, hash: string) {
  if (!hash || hash === "#") return false;
  return anchorPaths.has(pathname) || pathname.startsWith("/legal/");
}

export function HashAnchorScroll() {
  const pathname = usePathname();
  useEffect(() => {
    const hash = window.location.hash;
    if (!shouldCorrectHashScroll(pathname, hash)) return;
    let cancelled = false;
    const cancel = () => {
      cancelled = true;
    };
    const correct = () => {
      if (cancelled) return;
      const id = decodeURIComponent(hash.slice(1));
      document.getElementById(id)?.scrollIntoView({ block: "start" });
    };
    const timers = [0, 150, 450].map((delay) =>
      window.setTimeout(() => requestAnimationFrame(correct), delay),
    );
    window.addEventListener("touchstart", cancel, { passive: true });
    window.addEventListener("wheel", cancel, { passive: true });
    window.addEventListener("keydown", cancel);
    return () => {
      timers.forEach((timer) => window.clearTimeout(timer));
      window.removeEventListener("touchstart", cancel);
      window.removeEventListener("wheel", cancel);
      window.removeEventListener("keydown", cancel);
    };
  }, [pathname]);
  return null;
}
