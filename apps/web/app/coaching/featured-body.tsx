"use client";

import { useEffect, useState } from "react";
import dynamic from "next/dynamic";
import { PageLoading } from "@/components/page-loading";
import { loadFeaturedCoachIDs } from "@/lib/featured-coaches";
import { L } from "@/lib/i18n";
import { LazyCoachesView } from "./lazy-coaches-view";

const FeaturedCoachView = dynamic(() => import("./featured-coach-view").then((m) => m.FeaturedCoachView));

// /coaching の本体。特集コーチの並びを API から実行時に解決し（本体 #1193）、特集が1人以上なら
// 特集ページ、0人なら従来どおりコーチ一覧を出す。取得に失敗したら空の並びとして扱い、一覧に倒す。
// 解決が終わるまでは読み込み表示を出す。
// 両ビューとも使うときだけ読み込み、片方の部品をもう片方の起動時の JS に含めない（本体 #1165 のコード分割）。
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
  return coachIDs.length ? <FeaturedCoachView coachIDs={coachIDs} /> : <LazyCoachesView />;
}
