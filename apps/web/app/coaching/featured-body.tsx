"use client";

import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { FeaturedCoachView } from "./featured-coach-view";
import type { PublicCoach } from "@/lib/types";
import { CoachingGate } from "@/components/coaching-gate";
import { PageLoading } from "@/components/page-loading";
import { loadFeaturedCoachIDs } from "@/lib/featured-coaches";
import { L } from "@/lib/i18n";

// 特集コーチの並びを API から実行時に解決する（本体 #1193）。
// 解決中は読み込み表示、特集が0人なら準備中表示を出す。
// 取得に失敗したときは準備中と区別し、失敗の表示と再試行を出す（本体 #1433）。
const subscribe = () => () => {};

export default function FeaturedBody({ children, preview, initialCoaches }: { initialCoaches?: PublicCoach[]; children?: ReactNode; preview?: ReactNode }) {
  const browser = useSyncExternalStore(subscribe, () => true, () => false);
  const [coachIDs, setCoachIDs] = useState<string[] | null>(initialCoaches?.map(c => c.id) ?? null);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (initialCoaches && !attempt) return;
    let cancelled = false;
    loadFeaturedCoachIDs().then(
      (ids) => {
        if (!cancelled) setCoachIDs(ids);
      },
      () => {
        if (!cancelled) setFailed(true);
      },
    );
    return () => {
      cancelled = true;
    };
  }, [attempt, initialCoaches]);
  if (failed) {
    return (
      <div className="space-y-6">
      <div className="mx-auto max-w-md space-y-4">
        <p role="alert" className="text-sm text-red-400">{L("読み込みに失敗しました")}</p>
        <button
          type="button"
          className="rounded-full border border-slate-500 px-4 py-2 text-sm text-slate-100 transition-colors hover:border-blue-400 hover:text-white"
          onClick={() => {
            setFailed(false);
            setAttempt((value) => value + 1);
          }}
        >
          {L("もう一度読み込む")}
        </button>
      </div>
      {/* サーバーで描いたコーチ一覧（preview）があれば消さずに残す。API に届かなくても一覧と価格は読める（本番点検 2026-12-24 の8番）。 */}
      {preview ?? children}
      </div>
    );
  }
  // 読み込み中・0人でも FAQ（children）は描く。読み込み中は globals.css で隠れ、
  // 0人のときは準備中表示の下に出る（#1825）。
  if (!coachIDs) return (<><PageLoading screen label={L("読み込み中...")} />{children}</>);
  if (coachIDs.length === 0) return (<div className="space-y-6"><CoachingGate open={false}>{null}</CoachingGate>{children}</div>);
  return <>
    <div className="featured-live">
      {browser ? <FeaturedCoachView coachIDs={coachIDs} initialCoaches={initialCoaches}>{children}</FeaturedCoachView>
        : <PageLoading screen label={L("読み込み中...")} />}
    </div>
    {preview && <div className="featured-static">{preview}</div>}
  </>;
}
