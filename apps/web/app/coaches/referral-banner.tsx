"use client";

import Link from "next/link";
import { ChevronRight, Gift } from "lucide-react";
import { L } from "@/lib/i18n";

// コーチ一覧のヘッダー下に置く紹介キャンペーンのバナー（本体 #739、見出しのみの表示は #832）。
// /coaching と /coaches の両ルートで共有する CoachesView の先頭に置き、タブ行より上に表示する。
// 本体 #1601：見出しだけではクーポンの利用条件が伝わらないため、見出しの直下に条件行を隣接併記する
// （3,000円以上の申込み・有効期限6か月・本人のみ）。条件行は切り捨てず、バナーは2行が収まる高さにする。
// 特集ページでバナーを出すかどうか（使える申込みがある期間だけ）は featured-coach-view.tsx が決める。
// ログイン状態・購入実績によらず表示し、タップでログイン不要の説明ページ /referral へ移動する。閉じるボタンは付けない。
// 見出しは左右アイコンの間の領域で中央寄せにする（本体 #1043）。アイコンは両端のまま動かさない。
// 見出しは既定14px・390px以上で16px（本体 #1461：¥2,000 化で長くなった見出しが途切れないよう2px下げた）。
export function ReferralBanner() {
  const headline = L("2人に紹介すると2,000円分無料！");
  const conditions = L("3,000円以上の申込みで使える¥2,000クーポン・有効期限6か月・本人のみ");
  return (
    <Link
      href="/referral"
      aria-label={`${headline} ${conditions}`}
      className="flex min-h-14 items-center gap-2 rounded-xl bg-yellow-400/70 px-3 py-2 text-slate-900"
    >
      <Gift className="size-6 shrink-0" aria-hidden />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-center text-sm font-semibold min-[390px]:text-base">{headline}</span>
        <span className="block text-center text-[11px] leading-tight">{conditions}</span>
      </span>
      <ChevronRight className="size-5 shrink-0" aria-hidden />
    </Link>
  );
}
