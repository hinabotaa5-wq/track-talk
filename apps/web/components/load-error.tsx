"use client";

import { L } from "@/lib/i18n";

// 読み込み失敗を「0件」と区別して出し、その場で取り直せるようにする共通表示。
// 再試行は呼び出し側が取得をやり直す（画面の再読み込みはしない）。
export function LoadError({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <div className="space-y-2">
      <p role="alert" className="text-sm text-red-400">{message}</p>
      <button
        type="button"
        className="rounded-full border border-slate-500 px-4 py-2 text-sm text-slate-100 transition-colors hover:border-blue-400 hover:text-white active:scale-[0.98]"
        onClick={onRetry}
      >
        {L("もう一度読み込む")}
      </button>
    </div>
  );
}

// 一覧が上限で打ち切られていることを隠さないための注記。
// total が分かる画面は全件数も出し、分からない画面は表示件数だけを出す。
export function ListTruncationNote({ shown, total }: { shown: number; total?: number | null }) {
  if (typeof total === "number") {
    if (total <= shown) return null;
    return <p className="text-xs text-slate-300">{L("最新{count}件を表示しています（全{total}件）", { count: shown, total })}</p>;
  }
  return <p className="text-xs text-slate-300">{L("最新{count}件を表示しています", { count: shown })}</p>;
}
