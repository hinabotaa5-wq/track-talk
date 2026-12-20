"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachInviteForm } from "@/components/coach-invite";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { apiFetch } from "@/lib/api";
import { coachEventLabels, coachStatusLabels, coachTierLabels } from "@/lib/coach-recruit";
import { coachingEnabled } from "@/lib/features";
import { formatDateTime } from "@/lib/format";
import type { CoachApplication } from "@/lib/types";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";

// コーチの登録状況の確認と、招待コードの入力（本体 #1202）。
// コーチ登録は招待コードだけにしたので、プロフィールを入力して応募するフォームは出さない。
// 既存の応募は状態と読み取り専用の内容で確認でき、pending のときは取り下げられる。
// 通知や既存リンクの行き先を壊さないよう、パス /coach/apply は残す。

const statusNotes: Record<CoachApplication["status"], string> = {
  get pending() { return L("運営が内容を確認しています。"); },
  get approved() { return coachingEnabled ? L("コーチ登録が完了しました。コーチ画面で受付を始められます。") : L("コーチ登録が完了しました。コーチングは準備中です。活動の開始は公開後にご案内します。"); },
  get rejected() { return L("今回は見送りになりました。"); },
  get suspended() { return L("コーチの活動を停止しています。詳しくはお問い合わせください。"); },
  get withdrawn() { return L("コーチをやめました。"); },
  get ended() { return L("コーチの登録は終了しました。残りの報酬は次の支払日にお支払いします。詳しくはお問い合わせください。"); },
};

export default function CoachApplyPage() {
  const { session, token, loading, profile } = useAuth();
  const router = useRouter();
  const [application, setApplication] = useState<CoachApplication | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ application: CoachApplication | null }>("/v1/coach/me", { token })
      .then((d) => {
        if (cancelled) return;
        setApplication(d.application);
        setLoaded(true);
      })
      .catch(() => {
        if (!cancelled) setError(L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  if (loading || !session || (!loaded && !error)) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  // 招待コードを使える状態（#1188 の衝突規則と同じ）。suspended／ended と approved では出さない。
  const inviteOpen = !application || application.status === "pending" || application.status === "rejected" || application.status === "withdrawn";

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("コーチ登録")}</h1>
        <p className="text-sm text-slate-200">{L("コーチの登録状況を確認できます。招待コードをお持ちの方は、下の欄から登録できます。")}</p>
      </div>

      {application ? (
        <section className="space-y-1 rounded-xl border border-blue-400/40 bg-blue-500/15 p-3">
          <p className="text-sm font-semibold text-white">
            {coachStatusLabels[application.status]}
            <span className="ml-2 text-xs font-normal text-slate-300">{L("登録日 {v0}", { v0: formatDateTime(application.applied_at) })}</span>
          </p>
          <p className="text-sm text-slate-100">{statusNotes[application.status]}</p>
          {application.status === "approved" ? (
            <Link href="/coach" className="text-sm text-blue-300 underline">{L("コーチ画面へ")}</Link>
          ) : null}
          {application.status === "pending" ? (
            <Link href="/coach/withdraw" className="block text-sm text-blue-300 underline">{L("登録を取り下げる")}</Link>
          ) : null}
          {application.status === "pending" && coachingEnabled ? (
            <p className="text-xs text-slate-300">{L("結果を通知で受け取るには、")}<Link href="/me/push" className="text-blue-300 underline">{L("通知の設定")}</Link>{L("をしてください。")}</p>
          ) : null}
        </section>
      ) : null}

      {error ? <p className="text-sm text-red-400">{error}</p> : null}

      {inviteOpen && profile?.purchase_notice_required ? (
        <p className="rounded-xl border border-blue-400/40 bg-blue-500/15 p-3 text-sm text-slate-100">{L("コーチ登録は18歳以上であることが確認できる方のみです")}</p>
      ) : inviteOpen ? <CoachInviteForm token={token} onAccepted={setApplication} /> : null}

      {application ? (
        <dl className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
          <div>
            <dt className="text-xs text-slate-300">{L("名前")}</dt>
            <dd>{application.name || L("未登録")}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("登録区分")}</dt>
            <dd>{coachTierLabels[application.tier]}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("担当種目")}</dt>
            <dd>{application.events.map((g) => coachEventLabels[g]).join(L("、"))}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("記録")}</dt>
            <dd className="whitespace-pre-wrap">{application.best_record_display === "active_coach" ? L("現役コーチ") : application.best_record}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("成績や指導経験")}</dt>
            <dd className="whitespace-pre-wrap">{application.achievements}</dd>
          </div>
          {(application.sns_urls ?? []).length ? (
            <div>
              <dt className="text-xs text-slate-300">{L("SNS・ホームページ")}</dt>
              <dd className="mt-1 flex flex-wrap items-center gap-1.5">
                {application.sns_urls.map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
              </dd>
            </div>
          ) : null}
          {application.hitokoto ? (
            <div>
              <dt className="text-xs text-slate-300">{L("ひとこと")}</dt>
              <dd className="whitespace-pre-wrap">{application.hitokoto}</dd>
            </div>
          ) : null}
        </dl>
      ) : null}
    </div>
  );
}
