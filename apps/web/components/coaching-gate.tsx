"use client";

import { L } from "@/lib/i18n";
import { coachingEnabled } from "@/lib/features";
import { videoReviewStartNotice } from "@/lib/video-review-start";
import { CoachInviteLink } from "./coach-invite-link";

// 提供前は直接URLを開いても申込み画面を出さず、招待コードでのコーチ登録だけを案内する（本体 #1202）。
// 閉じる画面の layout から使う。API 側の COACHING_ENABLED と揃えること。
// open を渡すと、コーチングを開けていてもそれが偽の間は同じ準備中を出す（コーチ一覧など）。
export function CoachingGate({
  children,
  open = coachingEnabled,
  announceVideoReviewStart = false,
}: {
  children: React.ReactNode;
  open?: boolean;
  announceVideoReviewStart?: boolean;
}) {
  if (open) return children;

  const startNotice = announceVideoReviewStart ? videoReviewStartNotice() : null;
  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-3">
        <h1 className="text-2xl font-bold">{L("ただいま準備中です")}</h1>
        <p className="text-sm leading-relaxed text-slate-200">{L("スタンダードと継続プランは準備中です。いまは指導の申込み・チケットの購入を受け付けていません。コーチの登録は招待制です。")}</p>
        {startNotice && <p className="text-sm leading-relaxed text-slate-200">{startNotice}</p>}
      </div>
      <CoachInviteLink />
    </div>
  );
}
