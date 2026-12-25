"use client";
import { useEffect, useRef } from "react";
import { L } from "@/lib/i18n";

import { LoadingStopwatch } from "@/components/loading-stopwatch";
import { Button } from "@/components/ui/button";
import type { ConfirmRow } from "@/lib/purchase-confirm";

// PurchaseConfirm は、支払い画面へ進む前の最終確認（本体 #569）。確定ボタンを押すまで、何も送らず・何も確保しない。
// 確定を押してから画面が移るまで（pending のあいだ）は、画面全体を覆ってストップウォッチを回し、pendingLabel の文言を出す（本体 #917）。
// pendingLabel を渡さないときは「処理しています」。待ちが見えるよう、遅らせずに pending になった最初の描画から出す。
// pending のあいだは、この部品のオーバーレイ以外の部分を inert にして背面を不活性化する（操作できなくなる保証を、フォーカスの所在だけに依存させない）。
export function PurchaseConfirm({ rows, confirmLabel, onConfirm, onBack, pending, confirmDisabled, pendingLabel, topContent, children }: {
  rows: ConfirmRow[];
  confirmLabel: string;
  onConfirm: () => void;
  onBack: () => void;
  pending?: boolean;
  confirmDisabled?: boolean;
  pendingLabel?: string;
  // 確認項目の前に出すもの（選んだ動画の小さい再生表示など。本体 #2089）。
  topContent?: React.ReactNode;
  children?: React.ReactNode;
}) {
  const overlay = useRef<HTMLDivElement>(null);
  const sectionRef = useRef<HTMLElement>(null);
  // 確認画面へ移ったら一番上から見せる（本体 #2089）。記入欄の下部から進んでも
  // 確認画面の途中が表示されたままにならないようにする。
  useEffect(() => {
    if (typeof window.scrollTo === "function") window.scrollTo(0, 0);
  }, []);
  useEffect(() => {
    if (!pending) return;
    const previous = document.activeElement;
    overlay.current?.focus({ preventScroll: true });
    const inerted: HTMLElement[] = [];
    const section = sectionRef.current;
    if (section) {
      for (const child of section.children) {
        if (child instanceof HTMLElement && child !== overlay.current) {
          child.inert = true;
          inerted.push(child);
        }
      }
    }
    return () => {
      for (const element of inerted) element.inert = false;
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true });
    };
  }, [pending]);

  // 総額／お支払い額の行があれば、固定欄にも同じ金額を出す（本体 #2282）。
  // 確認項目が縦に長くても、価格と確定ボタンが見える位置に残るようにする。
  const totalRow = rows.find((row) => row.label === L("お支払い額")) ?? rows.find((row) => row.label === L("総額"));

  return (
    <section ref={sectionRef} aria-labelledby="purchase-confirm-heading" className="mb-[calc(6rem+env(safe-area-inset-bottom))] space-y-3 rounded-xl border border-blue-400/40 bg-blue-500/10 p-4 text-sm">
      <h2 id="purchase-confirm-heading" className="font-bold">{L("お申込み内容の確認")}</h2>
      {topContent}
      <dl className="space-y-2">
        {rows.map((row) => (
          <div key={row.label} className="space-y-0.5">
            <dt className="text-xs font-semibold text-slate-300">{row.label}</dt>
            <dd className={row.multiline ? "text-slate-100 whitespace-pre-wrap break-words" : "text-slate-100"}>{row.value}</dd>
          </div>
        ))}
      </dl>
      {children}
      {/* 価格とCTAは下部に固定する（本体 #2282）。下部ナビ（モバイル）の上に出し、重ねない。 */}
      <div data-testid="purchase-confirm-sticky" className="sticky bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-10 -mx-4 -mb-4 flex flex-col gap-2 border-t border-white/15 bg-slate-950/90 px-4 py-3 backdrop-blur md:bottom-0">
        {totalRow ? (
          <p className="flex items-baseline justify-between gap-3">
            <span className="text-xs font-semibold text-slate-300">{totalRow.label}</span>
            <span className="whitespace-nowrap text-base font-bold text-slate-100">{totalRow.value}</span>
          </p>
        ) : null}
        <Button type="button" className="w-full" disabled={pending || confirmDisabled} onClick={onConfirm}>{confirmLabel}</Button>
        <Button type="button" variant="secondary" className="w-full" disabled={pending} onClick={onBack}>{L("戻って直す")}</Button>
      </div>
      {pending ? (
        <div ref={overlay} role="status" aria-busy="true" tabIndex={-1}
          onKeyDown={(event) => { if (event.key === "Tab") event.preventDefault(); }}
          className="pointer-events-auto fixed inset-0 z-[110] flex flex-col items-center justify-center gap-2 bg-slate-950/70 p-6 text-center text-slate-200 backdrop-blur-md outline-none">
          <LoadingStopwatch />
          <p className="text-sm font-semibold">{pendingLabel ?? L("処理しています")}</p>
        </div>
      ) : null}
    </section>
  );
}
