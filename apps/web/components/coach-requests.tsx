"use client";

import { PremiumBadge, StandardBadge } from "@/components/premium-review";
import { isPremium } from "@/lib/premium";
import { ReviewInfoHistory } from "@/components/review-info-request";
import { apiFetch } from "@/lib/api";
import { LoadError } from "@/components/load-error";
import { formatDateTime, formatLocalDateTime, formatTimeLeft, formatYen } from "@/lib/format";
import { coachReviewStatusLabel } from "@/lib/review";
import { L, t, type Locale } from "@/lib/i18n";
import { coachEventLabels } from "@/lib/coach-recruit";
import type { CoachRequests, CoachReviewRequest } from "@/lib/types";
import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

// 対応中一覧は両プランとも同じ形：種目・区分・プラン印・返却期限と「依頼を開く」だけ。
// 相談文プレビューと大きいサムネイル（動画）は出さない（本体 #2094、履歴一覧と同じ形）。
function RequestSummary({ request, locale }: { request: CoachReviewRequest; locale: Locale }) {
  return (
    <div className="space-y-0.5">
      <p className="flex flex-wrap items-center gap-2 font-semibold text-white">
        <span>{coachEventLabels[request.event]}</span>
        {isPremium(request) ? <PremiumBadge /> : <StandardBadge />}
      </p>
      <p className="text-xs text-slate-300">{L("状態")}: {request.health_hold ? L("運営確認中") : coachReviewStatusLabel(request)}</p>
      {request.health_hold || request.status === "needs_info" ? null : (
        <p className="text-xs text-slate-300">
          {t(locale, "coach.reviewing.due", { date: formatDateTime(request.due_at) })}
          {formatLocalDateTime(request.due_at) ? <> · {L("あなたの現地時刻")}: {formatLocalDateTime(request.due_at)}</> : null}
          {" · "}{formatTimeLeft(request.due_at)}
        </p>
      )}
      {typeof request.coach_reward_yen === "number" ? (
        <p className="text-xs text-slate-300">{L("この依頼の報酬")}: {formatYen(request.coach_reward_yen)}</p>
      ) : null}
    </div>
  );
}

export function CoachRequestsSection({ token, locale }: { token: string | null; locale: Locale }) {
  const [data, setData] = useState<CoachRequests | null>(null);
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);

  const fetchRequests = useCallback(() => apiFetch<CoachRequests>("/v1/coach/requests?scope=reviewing", { token }), [token]);

  useEffect(() => {
    let cancelled = false;
    const load = () => {
      fetchRequests()
        .then((d) => {
          if (cancelled) return;
          setData(d);
          setLoadError("");
        })
        .catch(() => {
          if (!cancelled) setLoadError(t(locale, "coach.offers.loadError"));
        });
    };
    load();
    // 新着・返却済みの依頼を一覧に反映する。
    const timer = window.setInterval(load, 30000);
    const refresh = () => {
      if (document.visibilityState === "visible") load();
    };
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [fetchRequests, locale, attempt]);

  if (!data) return loadError ? <LoadError message={loadError} onRetry={() => { setLoadError(""); setAttempt((value) => value + 1); }} /> : null;

  return (
    <section className="space-y-2" id="reviewing">
      {data.reviewing.length === 0 ? <p className="text-sm text-slate-300">{t(locale, "coach.reviewing.empty")}</p> : null}
      <ul className="space-y-3">
        {data.reviewing.map((request) => (
          <li key={request.id} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3">
            <RequestSummary request={request} locale={locale} />
            {request.info_request && request.status === "needs_info" ? <ReviewInfoHistory info={request.info_request} viewer="coach" /> : null}
            <Link
              href={`/coach/requests/${request.id}`}
              className="flex min-h-11 w-full items-center justify-center rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white"
            >
              {!request.health_hold && request.status === "clarifying" ? t(locale, "coach.reviewing.writeFollowup") : t(locale, "coach.reviewing.open")}
            </Link>
          </li>
        ))}
      </ul>
      {loadError ? <LoadError message={loadError} onRetry={() => { setLoadError(""); setAttempt((value) => value + 1); }} /> : null}
    </section>
  );
}
