"use client";

import { L } from "@/lib/i18n";

// 購入時の動画保持案内（#1883 で延長・ダウンロード・保持管理は廃止し、30日のみ）。
export function VideoRetentionPurchaseNotice() {
  return <p className="rounded-xl border border-white/15 bg-white/5 p-3 text-sm leading-relaxed text-slate-200">
    {L("動画は、やりとりが終わってから30日間見返せます。その後は削除され、回答の文章だけが残ります。消える前にお知らせします。")}
  </p>;
}
