"use client";
import { PremiumBadge, StandardBadge } from "@/components/premium-review";
import { isPremium } from "@/lib/premium";
import { L, t } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";

import { useAuth } from "@/components/auth-provider";
import { CoachSubpageShell } from "@/components/coach-subpage";
import { PageLoading } from "@/components/page-loading";
import { ListTruncationNote, LoadError } from "@/components/load-error";
import { apiFetch } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import { formatDateTime } from "@/lib/format";
import type { CoachRequests, CoachReviewRequest } from "@/lib/types";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";

// 返却済みの添削の履歴（本体 #1014）。返却済み・補足回答待ちを、返却の新しい順に並べ、詳細（自分の返答）へ戻れるようにする。
// 閲覧専用で、自動更新はしない。一覧には動画を出さず、動画と自分の返答は詳細を開いたときに見る（運営者決定 2026-11-25）。
export default function CoachHistoryPage() {
  const { session, token, loading } = useAuth();
  const router = useRouter();
  const locale = useLocale();
  const [rows, setRows] = useState<CoachReviewRequest[] | null>(null);
  // 今までに返却した添削の件数（本体 #1233、コーチ画面の状態カードから移した）。一覧は最大100件なので、行数ではなく
  // API の completed_count を使う。キーが無い（古い API）ときは null のままで、行を出さない（0件と偽らない）。
  const [completedCount, setCompletedCount] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${encodeURIComponent("/coach/history")}`);
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<CoachRequests & { completed_count?: number }>("/v1/coach/requests?scope=completed", { token })
      .then((d) => {
        if (cancelled) return;
        setRows(d.completed ?? []);
        setCompletedCount(typeof d.completed_count === "number" ? d.completed_count : null);
        setError("");
      })
      .catch(() => { if (!cancelled) setError(L("履歴を読み込めませんでした")); });
    return () => { cancelled = true; };
  }, [token, attempt]);

  if (loading || !session || (rows === null && !error)) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <CoachSubpageShell title={L("履歴")}>
      {!error && completedCount !== null ? (
        <p className="text-sm text-slate-200">{t(locale, "coach.completedReviews", { count: completedCount })}</p>
      ) : null}
      {error ? <LoadError message={error} onRetry={() => { setError(""); setAttempt((value) => value + 1); }} /> : null}
      {/* 一覧は最新100件まで。全件数がそれを超えるときは打ち切りを出す。 */}
      {rows ? <ListTruncationNote shown={rows.length} total={completedCount} /> : null}
      {rows?.length === 0 ? <p className="text-sm text-slate-200">{L("まだ返却した添削はありません。")}</p> : null}
      <ul className="space-y-3">
        {rows?.map((request) => (
          <li key={request.id} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3">
            <div className="space-y-0.5">
              <p className="flex flex-wrap items-center gap-2 font-semibold text-white">
                {/* ティアは「コーチ」1種類だけなので行には出さない（本番点検 12/22：「100m · Coach」と出ていた）。 */}
                <span>{coachEventLabels[request.event]}</span>
                {isPremium(request) ? <PremiumBadge /> : <StandardBadge />}
              </p>
              {request.health_hold ? <p>{L("運営確認中")}</p> : request.returned_at ? (
                <p className="text-xs text-slate-300">{L("回答 {date}", { date: formatDateTime(request.returned_at) })}</p>
              ) : null}
            </div>
            <Link
              href={`/coach/requests/${request.id}`}
              className="flex min-h-11 w-full items-center justify-center rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white"
            >
              {t(locale, "coach.reviewing.open")}
            </Link>
          </li>
        ))}
      </ul>
    </CoachSubpageShell>
  );
}
