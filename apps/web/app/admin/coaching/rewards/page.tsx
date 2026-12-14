"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { CoachRewardLines, type CoachRewardLine } from "@/components/coach-rewards";
import { PageLoading } from "@/components/page-loading";
import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

// A13 (CM-07): 合意通貨報酬の管理明細。送金アダプタが未接続の間、
// ここから実送金は行わない（送金記録の作成・送信は API 側で拒否される）。
export default function CoachRewardsAdmin() {
  const { session, token, loading } = useAuth();
  const [lines, setLines] = useState<CoachRewardLine[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!token) return;
    let alive = true;
    apiFetch<{ rewards: CoachRewardLine[] }>("/v1/admin/coaching/rewards", { token })
      .then((d) => { if (alive) setLines(d.rewards); })
      .catch(() => { if (alive) setError(L("読み込みに失敗しました")); });
    return () => { alive = false; };
  }, [token]);
  if (loading || !session) return <PageLoading screen label={L("読み込み中...")} />;
  return (
    <main className="mx-auto max-w-2xl space-y-4 p-4">
      <h1 className="text-lg font-bold">{L("合意通貨の報酬明細")}</h1>
      <p className="text-sm text-slate-300">
        {L("本人確認・税務身分が未確定のコーチは送金対象になりません。送金アダプタ未接続の間は実送金しません。")}
      </p>
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {lines === null && !error
        ? <p className="text-sm text-slate-300">{L("読み込み中...")}</p>
        : <CoachRewardLines lines={lines ?? []} />}
    </main>
  );
}
