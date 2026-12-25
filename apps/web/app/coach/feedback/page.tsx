"use client";
import { reviewPlainText } from "@/lib/review-plain-text";
import { L, t } from "@/lib/i18n";

import { useAuth } from "@/components/auth-provider";
import { useLocale } from "@/components/locale-provider";
import { CoachSubpageShell } from "@/components/coach-subpage";
import { PageLoading } from "@/components/page-loading";
import { ListTruncationNote, LoadError } from "@/components/load-error";
import { apiFetch } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import { formatDateTime } from "@/lib/format";
import type { CoachEvent, CoachFeedback } from "@/lib/types";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";

// 選手からの感想（本体 #911、#1883 で即時・非匿名化）。
// 非匿名分はどの依頼への感想かが分かるよう、種目・送信日・依頼へのリンクを出す。
// 匿名分（#1883 以前に送られたもの）は約束どおり本文だけを出す。
export default function CoachFeedbackPage() {
  const { session, token, loading } = useAuth();
  const locale = useLocale();
  const router = useRouter();
  const [rows, setRows] = useState<CoachFeedback[] | null>(null);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${encodeURIComponent("/coach/feedback")}`);
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ feedbacks: CoachFeedback[] }>("/v1/coach/feedback", { token })
      .then((d) => { if (!cancelled) { setRows(d.feedbacks); setError(""); } })
      .catch(() => { if (!cancelled) setError(L("感想を読み込めませんでした")); });
    return () => { cancelled = true; };
  }, [token, attempt]);

  if (loading || !session || (rows === null && !error)) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <CoachSubpageShell title={t(locale, "coach.feedback")}>
      {error ? <LoadError message={error} onRetry={() => { setError(""); setAttempt((value) => value + 1); }} /> : null}
      {/* API は最新200件までしか返さない。上限に達したら打ち切りを出す。 */}
      {rows && rows.length >= 200 ? <ListTruncationNote shown={rows.length} /> : null}
      {rows?.length === 0 ? <p className="text-sm text-slate-200">{L("まだ感想はありません。")}</p> : null}
      <ul className="space-y-2">
        {rows?.map((f) => (
          <li key={f.id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
            {!f.anonymous && f.request_id ? (
              <p className="text-xs text-slate-300">
                <Link href={`/coach/requests/${f.request_id}`} className="text-blue-300 underline">
                  {f.event ? (coachEventLabels[f.event as CoachEvent] ?? f.event) : L("添削への感想")}
                </Link>
                {f.created_at ? <span> · {formatDateTime(f.created_at)}</span> : null}
              </p>
            ) : null}
            <p className="whitespace-pre-wrap break-words">{reviewPlainText(f.body)}</p>
          </li>
        ))}
      </ul>
    </CoachSubpageShell>
  );
}
