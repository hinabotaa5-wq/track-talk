"use client";

import { useEffect, useState, type ReactNode } from "react";
import dynamic from "next/dynamic";
import { CoachingGate } from "@/components/coaching-gate";
import { PageLoading } from "@/components/page-loading";
import { loadFeaturedCoachIDs } from "@/lib/featured-coaches";
import { L } from "@/lib/i18n";

// 表示側の読み込み中もストップウォッチを続ける。FAQ（children）は読み込み表示と並べて描き、
// globals.css の規則で隠す（初期 HTML に残すため描画自体は止めない。#1825）。
const FeaturedCoachView = dynamic(() => import("./featured-coach-view").then((m) => m.FeaturedCoachView), {
  loading: () => <PageLoading screen label={L("読み込み中...")} />,
});

// 特集コーチの並びを API から実行時に解決する（本体 #1193）。
// 解決中は読み込み表示、特集が0人なら準備中表示を出す。
// 取得に失敗したときは準備中と区別し、失敗の表示と再試行を出す（本体 #1433）。
export default function FeaturedBody({ children, preview }: { children?: ReactNode; preview?: ReactNode }) {
  const [coachIDs, setCoachIDs] = useState<string[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  // 表示部品の読み込みを、特集の一覧の取得と並べて始める（取得が終わってから読み込み始めると1段待ちが増える。点検 2026-12-22 M2）。
  useEffect(() => {
    void import("./featured-coach-view").catch(() => {});
  }, []);
  useEffect(() => {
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
  }, [attempt]);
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
  if (!coachIDs) return preview ?? (<><PageLoading screen label={L("読み込み中...")} />{children}</>);
  if (coachIDs.length === 0) return (<div className="space-y-6"><CoachingGate open={false}>{null}</CoachingGate>{children}</div>);
  return <FeaturedCoachView coachIDs={coachIDs}>{children}</FeaturedCoachView>;
}
