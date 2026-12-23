"use client";
import { PremiumBadge } from "@/components/premium-review";
import { isPremium } from "@/lib/premium";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { ListTruncationNote, LoadError } from "@/components/load-error";

import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import { formatDateTime } from "@/lib/format";
import { reviewStatusLabels } from "@/lib/review";
import type { Meta, MyReviewRequestListItem } from "@/lib/types";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";

// 自分が送ったフォーム添削の依頼の一覧。
// 運営者決定（2026-12-05、本体 #1267）：?plan=premium ではプレミアムの依頼だけを「プレミアムの依頼」として、
// それ以外（クエリなし・未知の値）ではプレミアム以外の依頼だけを「スタンダードの依頼」として出す。
// 取得（per_page=50）は変えず、取得済みの一覧をクライアント側で絞り込む。
// 50件を超える人は「さらに前の依頼を見る」で次の50件を足していく（点検 2026-12-22 L3。以前は古い依頼に辿り着けなかった）。
const PER_PAGE = 50;
function MyReviewRequestsPage() {
  const { session, token, loading } = useAuth();
  const router = useRouter();
  const params = useSearchParams();
  const premiumView = params.get("plan") === "premium";
  const [requests, setRequests] = useState<MyReviewRequestListItem[] | null>(null);
  const [total, setTotal] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [page, setPage] = useState(1);
  const [moreLoading, setMoreLoading] = useState(false);
  const [moreError, setMoreError] = useState("");

  useEffect(() => {
    if (!loading && !session) {
      // 戻り先はクエリを含める（プレミアムの一覧へ戻れるように）。
      router.replace(`/login?next=${encodeURIComponent("/me/coaching/requests" + (params.toString() ? `?${params}` : ""))}`);
    }
  }, [loading, session, router, params]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ requests: MyReviewRequestListItem[]; meta: Meta }>(`/v1/me/coaching/requests?per_page=${PER_PAGE}`, { token })
      .then((d) => {
        if (cancelled) return;
        setRequests(d.requests ?? []);
        setPage(1);
        setMoreError("");
        setTotal(typeof d.meta?.total === "number" ? d.meta.total : null);
        setError("");
      })
      .catch(() => {
        if (!cancelled) setError(L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, attempt]);

  async function loadMore() {
    if (!token || moreLoading) return;
    setMoreLoading(true);
    setMoreError("");
    try {
      const next = page + 1;
      const d = await apiFetch<{ requests: MyReviewRequestListItem[]; meta: Meta }>(`/v1/me/coaching/requests?per_page=${PER_PAGE}&page=${next}`, { token });
      // 読み込みの間に新しい依頼が増えると境目の行が重なるので、ID で重複を除く。
      setRequests((current) => {
        const seen = new Set((current ?? []).map((r) => r.id));
        return [...(current ?? []), ...(d.requests ?? []).filter((r) => !seen.has(r.id))];
      });
      if (typeof d.meta?.total === "number") setTotal(d.meta.total);
      setPage(next);
    } catch {
      setMoreError(L("読み込みに失敗しました"));
    } finally {
      setMoreLoading(false);
    }
  }

  if (error && !requests) {
    return (
      <div className="mx-auto max-w-md">
        <LoadError message={error} onRetry={() => { setError(""); setAttempt((value) => value + 1); }} />
      </div>
    );
  }
  if (loading || !session || !requests) return <PageLoading screen label={L("読み込み中...")} />;
  const shown = requests.filter((r) => isPremium(r) === premiumView);

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{premiumView ? L("プレミアムの依頼") : L("スタンダードの依頼")}</h1>
      {/* 取得は最新50件まで。全件数がそれを超えるときは、古い依頼が見えていないことを出す。 */}
      <ListTruncationNote shown={requests.length} total={total} />
      {error ? <LoadError message={error} onRetry={() => { setError(""); setAttempt((value) => value + 1); }} /> : null}
      {shown.length === 0 ? (
        <p className="text-sm text-slate-200">{premiumView ? L("まだ依頼はありません。プレミアムは、プレミアム価格を設定しているコーチがいる場合にのみ申し込めます。設定しているコーチがいない間は申し込めません。") : L("まだ依頼はありません。")}<Link href="/coaching" className="text-blue-300 underline">{L("コーチング")}</Link>{premiumView ? L("で確認できます。") : L("から依頼できます。")}</p>
      ) : null}
      <ul className="space-y-2">
        {shown.map((r) => (
          <li key={r.id}>
            <Link
              href={`/coaching/requests/${r.id}`}
              className="flex items-center justify-between gap-3 rounded-xl border border-white/20 glass bg-white/10 p-3"
            >
              <span className="space-y-0.5">
                <span className="flex items-center gap-2 text-sm font-semibold text-white">{(r.events?.length ? r.events : [r.event]).map((event) => coachEventLabels[event]).join(L("、"))}{isPremium(r) ? <PremiumBadge /> : null}</span>
                <span className="block text-xs text-slate-300">{formatDateTime(r.created_at)}</span>
              </span>
              <span className="flex shrink-0 flex-col items-end gap-1">
                <span className="text-xs text-blue-300">{r.health_hold ? L("運営確認中") : r.canceled_at ? L("依頼をキャンセルしました") : r.withdrawal ? L("コーチの都合で終了しました") : reviewStatusLabels[r.status]}</span>
                {/* 回答を開いたものには「開封済み」を付ける（本体 #2095、スタンダード・プレミアム共通）。 */}
                {r.athlete_opened_at ? <span className="rounded-full border border-white/25 bg-white/10 px-2 py-0.5 text-xs text-slate-200">{L("開封済み")}</span> : null}
              </span>
            </Link>
          </li>
        ))}
      </ul>
      {typeof total === "number" && requests.length < total ? (
        <div className="space-y-2 text-center">
          {moreError ? <p role="alert" className="text-sm text-red-300">{moreError}</p> : null}
          <button type="button" onClick={() => void loadMore()} disabled={moreLoading} className="min-h-11 rounded-full border border-white/25 bg-white/10 px-4 text-sm text-white disabled:opacity-60">
            {moreLoading ? L("読み込み中...") : L("さらに前の依頼を見る")}
          </button>
        </div>
      ) : null}
    </div>
  );
}

export default function Page() {
  return (
    <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}>
      <MyReviewRequestsPage />
    </Suspense>
  );
}
