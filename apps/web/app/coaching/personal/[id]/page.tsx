"use client";
import { VideoRetentionPanel } from "@/components/video-retention";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { SupportTermsNotice } from "@/components/support-terms-notice";

import { CoachingSupportPanel } from "@/components/coaching-support";
import { CoachingInPersonPanel } from "@/components/coaching-in-person";

import { CoachingConsultations } from "@/components/coaching-consultations";

import { useAuth } from "@/components/auth-provider";
import { CoachAvatar } from "@/components/coach-photo";
import { Button } from "@/components/ui/button";
import { contractPeriod, ContractDetails } from "@/components/coaching-contracts";
import { CoachingMessages } from "@/components/coaching-messages";
import { CoachingAbsence } from "@/components/coaching-absence";
import { SenseNoteSharing } from "@/components/sense-note-sharing";
import { GuardianLinkForm } from "@/components/guardian-link-form";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { contractStatusLabel } from "@/lib/coaching-plan";
import { formatDateTime, formatYen } from "@/lib/format";
import type { CoachingContract } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";

// 無料相談の提案から成立した1ヶ月プラン（動画への返答が無制限）か。
function supportConsultContract(c: CoachingContract): boolean {
  return c.service_type === "competition_support" && c.video_reviews === 0;
}

// 支払いのあと戻ってきたとき、Stripe からの知らせが届いて期間が始まるまで、何回か読み直す。
const paidPolls = 10;

// 始まる前の案内。支払いがあるか、18歳未満か、見ているのがコーチかで変わる。
function waitingText(contract: CoachingContract, isCoach: boolean): string {
  const by = formatDateTime(contract.start_by ?? "");
  if (isCoach) {
    if (contract.minor && contract.payment_required) return L("保護者の同意とお支払いを待っています。{by}までに済むと始まります。", { by });
    if (contract.payment_required) return L("お支払いを待っています。{by}までに支払いがあると始まります。", { by });
    return L("保護者の同意を待っています。{by}までに同意があると始まります。", { by });
  }
  if (contract.minor && contract.payment_required) {
    return L("コーチが引き受けました。保護者が{by}までに、保護者のページからこの申し込みに同意してお支払いをすると始まります。保護者に知らせてください。", { by });
  }
  if (contract.payment_required) return L("コーチが引き受けました。{by}までにお支払いください。支払った時から期間が始まります。", { by });
  return L("コーチが引き受けました。保護者が{by}までに、同意のページからこの申し込みに同意すると始まります。保護者に知らせてください。", { by });
}

// パーソナル指導の1件。申し込んだ人とコーチが見る。期間中と終わったあとは、やりとり欄を出す。
function CoachingContractView() {
  const { id } = useParams<{ id: string }>();
  const paid = useSearchParams().get("paid") === "1";
  const [polls, setPolls] = useState(0);
  const { session, token, loading } = useAuth();
  const router = useRouter();
  const [retentionRefresh, setRetentionRefresh] = useState(0);
  const [hidingVideos, setHidingVideos] = useState(false);
  const [contract, setContract] = useState<CoachingContract | null>(null);
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ contract: CoachingContract }>(`/v1/coaching/contracts/${id}`, { token })
      .then((d) => {
        if (!cancelled) setContract(d.contract);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof ApiRequestError ? err.message : L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [id, token, polls]);

  // 支払いから戻ってきたのにまだ始まっていなければ、少し待って読み直す。
  const waitingForPayment = paid && contract?.status === "accepted" && polls < paidPolls;
  useEffect(() => {
    if (!waitingForPayment) return;
    const t = window.setTimeout(() => setPolls((n) => n + 1), 2000);
    return () => window.clearTimeout(t);
  }, [waitingForPayment, polls]);

  async function pay() {
    if (!acquire()) return;
    setError("");
    try {
      const d = await apiFetch<{ checkout_url: string }>(`/v1/coaching/contracts/${id}/checkout`, { method: "POST", token });
      window.location.href = d.checkout_url;
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("お支払いの画面を開けませんでした"));
      release();
    }
  }

  async function cancel() {
    if (!confirm(L("申し込みを取り下げますか？"))) return;
    if (!acquire()) return;
    try {
      const d = await apiFetch<{ contract: CoachingContract }>(`/v1/coaching/contracts/${id}/cancel`, { method: "POST", token });
      setContract((c) => (c ? { ...c, status: d.contract.status } : c));
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("送信に失敗しました"));
    } finally {
      release();
    }
  }

  if (error && !contract) return <p className="text-sm text-red-400">{error}</p>;
  if (loading || !session || !contract) return <PageLoading screen label={L("読み込み中...")} />;

  const isCoach = contract.role === "coach";

  const backHref = isCoach ? "/coach" : "/me/coaching/personal";
  const backLabel = isCoach ? L("コーチ画面へ") : L("申し込みの一覧へ");
  const partnerName = isCoach
    ? L("選手")
    : (contract.coach?.name ?? L("名前なし"));
  return (
    <div className="mx-auto max-w-md space-y-6">
      <header className="sticky top-0 z-10 -mx-4 flex items-center gap-3 bg-background/80 px-4 py-3 backdrop-blur">
        <Link href={backHref} aria-label={backLabel} className="shrink-0 text-2xl leading-none text-slate-100">
          ‹
        </Link>
        {isCoach ? (
          <CoachAvatar url="" name="選手" size={36} />
        ) : contract.coach ? (
          <CoachAvatar url={contract.coach.photo_url} name={contract.coach.name} size={36} />
        ) : null}
        <div className="min-w-0">
          <h1 className="truncate text-base font-bold text-white">{partnerName}</h1>
          <p className="text-xs font-semibold text-blue-300">{contractStatusLabel(contract)}</p>
        </div>
      </header>

      <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
        <details>
          <summary className="cursor-pointer font-semibold">{L("申し込み内容")}</summary>
          <div className="mt-3 space-y-3">
            <ContractDetails contract={contract} />
            {contract.starts_at ? <p className="text-sm text-slate-200">{L("期間: {v0}", { v0: contractPeriod(contract) })}</p> : null}
          </div>
        </details>
        {contract.status === "applied" ? (
          <p className="text-sm text-slate-200">{L("{v0}までにコーチから返事が届きます。", { v0: formatDateTime(contract.respond_by) })}</p>
        ) : null}
        {contract.status === "accepted" && contract.start_by ? (
          <p className="text-sm text-slate-200">{waitingText(contract, isCoach)}</p>
        ) : null}
        {!isCoach && contract.payment ? (
          <p className="text-xs text-slate-300">{L("お支払い {v0}（{v1}）{v2}", { v0: formatYen(contract.payment.amount_yen), v1: formatDateTime(contract.payment.paid_at), v2: contract.payment.refunded_yen > 0 && contract.payment.refunded_at
              ? L(" · 返金 {amount}（{at}）", { amount: formatYen(contract.payment.refunded_yen), at: formatDateTime(contract.payment.refunded_at) })
              : "" })}</p>
        ) : null}
      </section>

      {contract.status === "active" && contract.plan_kind === "period" ? (
        <SenseNoteSharing contractId={contract.id} token={token} isCoach={isCoach} startsAt={contract.starts_at} />
      ) : null}

      {!isCoach && !contract.minor && contract.payment_required && contract.status === "accepted" ? (
        waitingForPayment ? (
          <p className="rounded-xl border border-blue-400/40 bg-blue-500/15 p-3 text-sm text-slate-100">{L("お支払いを確かめています。このままお待ちください。")}</p>
        ) : (
          <div className="space-y-2">
            {supportConsultContract(contract) ? <SupportTermsNotice priceYen={contract.price_yen} days={contract.duration_days} /> : null}
            <Button type="button" className="w-full" disabled={pending} onClick={() => void pay()}>{L("お支払いへ進む（{v0}）", { v0: formatYen(contract.price_yen) })}</Button>
            <p className="text-xs text-slate-300">{L("カード・Apple Pay・Google Pay で払えます。始まってから72時間コーチの書き込みがなければ、全額を返金します。")}</p>
          </div>
        )
      ) : null}

      {!isCoach && contract.minor && contract.status === "accepted" ? <GuardianLinkForm token={token} /> : null}

      {contract.status === "active" || contract.status === "ended" || contract.status === "refunded" ? <CoachingAbsence contract={contract} token={token} /> : null}

      {contract.status === "active" || contract.status === "suspended" || contract.status === "ended" || contract.status === "refunded" ? (
        <>
          <VideoRetentionPanel kind="contract" id={contract.id} token={token} revision={contract.status}
            onChange={(hiding) => {
              setHidingVideos(Boolean(hiding));
              if (!hiding) setRetentionRefresh((value) => value + 1);
            }}
          />
          {!hidingVideos ? <CoachingMessages key={retentionRefresh} contract={contract} token={token} /> : null}
        </>
      ) : null}

      {contract.fulfillment_version === 1 ? <CoachingSupportPanel contract={contract} token={token} /> : null}
      {contract.fulfillment_version === 2 ? <CoachingInPersonPanel contract={contract} token={token} /> : null}

      {contract.service_type === "competition_support" ? null : <CoachingConsultations rootID={contract.id} kind="contract" token={token} />}

      {!isCoach && contract.status === "applied" ? (
        <button
          type="button"
          disabled={pending}
          onClick={() => void cancel()}
          className="min-h-11 w-full rounded-md border border-white/25 bg-white/10 px-4 text-sm font-semibold text-slate-100 transition active:scale-[0.98] disabled:opacity-50"
        >{L("申し込みを取り下げる")}</button>
      ) : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </div>
  );
}

export default function CoachingContractPage() {
  return (
    <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}>
      <CoachingContractView />
    </Suspense>
  );
}
