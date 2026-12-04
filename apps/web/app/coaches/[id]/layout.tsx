"use client";

import { useEffect } from "react";
import { useParams, useRouter } from "next/navigation";
import { loadFeaturedCoachIDs } from "@/lib/featured-coaches";

// 特集モード（本体 #985）では、特集コーチ（複数可、本体 #1063）以外の詳細（直URL・相談の入口を含む）を特集ページへ戻す。
// 指定は API の DB が正本（本体 #1193）なので、クライアント側で特集の並びを解決してから判定する。
// 解決が終わるまでは子要素をそのまま出す（データは API のゲートと詳細 API の 404 で守られる）。
// API も特集コーチ以外を 404 にするので、見た目だけの出し分けではない。
export default function CoachDetailLayout({ children }: { children: React.ReactNode }) {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  useEffect(() => {
    let cancelled = false;
    loadFeaturedCoachIDs().then((ids) => {
      if (cancelled) return;
      const id = decodeURIComponent(params.id ?? "");
      if (ids.length && !ids.includes(id)) router.replace("/coaching");
    });
    return () => {
      cancelled = true;
    };
  }, [params.id, router]);
  return <>{children}</>;
}
