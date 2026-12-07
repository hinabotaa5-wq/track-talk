"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { CoachAvatar } from "@/components/coach-photo";
import { CoachNameWithKana } from "@/components/coach-name-kana";
import { CoachEventChips, CoachEventEmpty, filterCoachesByEvent, type CoachEventFilter } from "@/components/coach-event-filter";
import { apiFetch } from "@/lib/api";
import { rememberCoachDetailPreview } from "@/lib/coach-detail-preview";
import { coachEventLabels } from "@/lib/coach-recruit";
import { supportPlanListEnabled } from "@/lib/features";
import { coachDisplayText, coachKanaReading } from "@/lib/coach-display";
import type { SupportPlanCoach } from "@/lib/types";
import { priceHintLabel } from "@/lib/support-consult";
import Link from "next/link";
import { useEffect, useState } from "react";

// サポートプランの入口の一覧（本体 #486）。動画添削の指名一覧とは別のリスト。
// 種別の絞り込み（すべて／大会まで／対面）は置かない。初期表示は対象コーチ全員で、残る絞り込みは種目チップのみ
// （両一覧共通の既存部品）。対面は表示しない（コード・データは残し、API 側で無効のまま）。
// 並びは API の公平なローテーションのまま。★・件数・売上・残り枠などの人気の指標は出さない。
function CoachCard({ c, fetchedAt }: { c: SupportPlanCoach; fetchedAt: number }) {
  const cs = c.competition_support;
  if (!cs) return null;
  const displayName = coachDisplayText(c.nickname, c.nickname_en);
  const kana = coachKanaReading(c.nickname);
  // 詳細はサポートプランの文脈で開き、サポートプランの節だけを出す（本体 #694）。
  return (
    <li id={`support-coach-${c.id}`} className="min-w-0">
      <Link href={`/coaches/${encodeURIComponent(c.id)}?tab=support`} onNavigate={() => rememberCoachDetailPreview({
        id: c.id, nickname: c.nickname, nickname_en: c.nickname_en, photo_url: c.photo_url, events: c.events, support_consult: cs,
      }, fetchedAt)} className="glass flex h-full gap-3 rounded-xl border border-white/20 bg-white/10 p-3 text-sm transition-colors hover:border-blue-400/50 hover:bg-white/15">
        <CoachAvatar url={c.photo_url} name={displayName} size={56} />
        <div className="min-w-0 flex-1 space-y-1.5 break-words">
          {/* 名前の読み（本体 #1386）。日本語表示で対応表にあるコーチだけ。読みの中心は名前の中心（本体 #1404、国旗は出さない）。 */}
          <CoachNameWithKana as="p" nameClassName="font-bold text-white" flag="" name={displayName ?? L("名前なし")} kana={kana} gapClassName="gap-y-1.5" />
          <p className="text-xs text-slate-200">{c.events.map((e) => coachEventLabels[e]).join(L("、"))}</p>
          <div className="text-xs text-slate-200">
            <span className="font-semibold text-slate-100">{L("1ヶ月プラン")}</span>{" "}
            {cs.reception.status === "open" ? L("受付中") : L("受付停止中")}
            {priceHintLabel(cs.price_min_yen, cs.price_max_yen) ? L(" · 目安 {v0}", { v0: priceHintLabel(cs.price_min_yen, cs.price_max_yen) }) : ""}
            {cs.reception.status === "open" ? L(" · 無料相談できます") : ""}
          </div>
        </div>
      </Link>
    </li>
  );
}

export function SupportPlanList({ onSettled }: { onSettled?: () => void }) {
  const [result, setResult] = useState<{ coaches: SupportPlanCoach[]; fetchedAt: number } | null>(null);
  const [error, setError] = useState("");
  const [event, setEvent] = useState<CoachEventFilter>("all");

  useEffect(() => {
    if (!supportPlanListEnabled) return;
    let cancelled = false;
    apiFetch<{ coaches: SupportPlanCoach[] }>("/v1/coaches/support-plan")
      .then((d) => {
        if (cancelled) return;
        setResult({ coaches: d.coaches, fetchedAt: Date.now() });
        onSettled?.();
      })
      .catch(() => {
        if (cancelled) return;
        setError(L("読み込みに失敗しました"));
        onSettled?.();
      });
    return () => { cancelled = true; };
    // 初回の取得だけを知らせる。以後の再取得はない。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (!supportPlanListEnabled) {
    return <p className="rounded-xl border border-blue-400/40 bg-blue-500/10 p-4 text-center font-semibold text-slate-100">{L("継続プランは準備中です")}</p>;
  }
  // 初回の取得が終わるまでは種目チップも出さず、ストップウォッチだけにする（screen 扱い）。
  if (!result && !error) return <PageLoading screen label={L("読み込み中...")} />;
  // 種目の絞り込みだけが効く。並びは API の順のまま。
  const shown = filterCoachesByEvent(result?.coaches ?? [], event);
  return (
    <div className="space-y-3">
      <CoachEventChips value={event} onChange={setEvent} />
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {result && shown.length === 0 && event === "all" ? <p className="text-sm text-slate-200">{L("まだいません")}</p> : null}
      {result && shown.length === 0 && event !== "all" ? <CoachEventEmpty onReset={() => setEvent("all")} /> : null}
      <ul className="space-y-3">{result && shown.map((c) => <CoachCard key={c.id} c={c} fetchedAt={result.fetchedAt} />)}</ul>
    </div>
  );
}
