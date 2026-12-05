"use client";

import { useEffect, useState } from "react";
import dynamic from "next/dynamic";
import { CoachingGate } from "@/components/coaching-gate";
import { PageLoading } from "@/components/page-loading";
import { loadFeaturedCoachIDs } from "@/lib/featured-coaches";
import { L } from "@/lib/i18n";

const FeaturedCoachView = dynamic(() => import("./featured-coach-view").then((m) => m.FeaturedCoachView));

// 特集コーチの並びを API から実行時に解決する（本体 #1193）。
// 解決中は読み込み表示、特集が0人なら準備中表示を出す。
export default function FeaturedBody() {
  const [coachIDs, setCoachIDs] = useState<string[] | null>(null);
  useEffect(() => {
    let cancelled = false;
    loadFeaturedCoachIDs().then((ids) => {
      if (!cancelled) setCoachIDs(ids);
    });
    return () => {
      cancelled = true;
    };
  }, []);
  if (!coachIDs) return <PageLoading screen label={L("読み込み中...")} />;
  if (coachIDs.length === 0) return <CoachingGate open={false}>{null}</CoachingGate>;
  return <FeaturedCoachView coachIDs={coachIDs} />;
}
