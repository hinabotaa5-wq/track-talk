"use client";
import { L } from "@/lib/i18n";

import { useAuth } from "@/components/auth-provider";
import { CoachCommerceSection } from "@/components/coach-commerce";
import { CoachSubpageShell } from "@/components/coach-subpage";
import { PageLoading } from "@/components/page-loading";
import { useRouter } from "next/navigation";
import { useEffect } from "react";

// 身元情報の登録（本体 #1593）。継続プランの休眠フラグからは切り離し、承認済みコーチが開ける。
// 承認可否の最終判定は身元保管庫側のチェックに委ねる。
export default function CoachCommercePage() {
  const { session, loading } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent("/coach/commerce")}`);
    }
  }, [loading, session, router]);

  if (loading || !session) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <CoachSubpageShell title={L("身元情報")}>
      <CoachCommerceSection />
    </CoachSubpageShell>
  );
}
