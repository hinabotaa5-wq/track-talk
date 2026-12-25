"use client";

import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { useLocale } from "@/components/locale-provider";
import { PageLoading } from "@/components/page-loading";
import { Button } from "@/components/ui/button";
import { apiErrorText, apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";
import { formatUsdCents } from "@/lib/us-tax-quote";

type Checkout = { paid_at: string | null; total_cents: number; expired: boolean };

// 確認中のときに取り直す間隔と回数（約1分）。それを過ぎたら「もう一度確認する」を出す。
const checkoutPollMs = 3000;
const checkoutPollLimit = 20;

export default function USDCheckoutStatusPage() {
  useLocale();
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const { token, session, sessionLoading } = useAuth();
  const [result, setResult] = useState<{ id: string; checkout?: Checkout; error?: string }>();

  useEffect(() => {
    if (!sessionLoading && !session) {
      router.replace("/login?next=" + encodeURIComponent("/coaching/checkout/" + id));
    }
  }, [id, router, session, sessionLoading]);

  // 支払い直後は Stripe からの通知が届くまで「確認中」になるので、少しの間だけ取り直す（本番点検 12/22）。
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!token) return;
    const controller = new AbortController();
    apiFetch<Checkout>("/v1/coaching/us-checkouts/" + encodeURIComponent(id), { token, signal: controller.signal })
      .then((checkout) => {
        if (!controller.signal.aborted) setResult({ id, checkout });
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) setResult({ id, error: apiErrorText(err, L("決済状況を読み込めませんでした")) });
      });
    return () => controller.abort();
  }, [id, token, attempt]);
  const waiting = result?.id === id && !!result.checkout && !result.checkout.paid_at && !result.checkout.expired;
  useEffect(() => {
    if (!waiting || attempt >= checkoutPollLimit) return;
    const timer = window.setTimeout(() => setAttempt((n) => n + 1), checkoutPollMs);
    return () => window.clearTimeout(timer);
  }, [waiting, attempt]);

  if (sessionLoading || !session || result?.id !== id) return <PageLoading label={L("お支払いの状況を確認しています。")} />;
  const checkout = result.checkout;
  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-xl font-bold">{L("決済状況")}</h1>
      {result.error ? <p role="alert">{result.error}</p> : null}
      {checkout ? (
        <div className="app-card space-y-2 p-4">
          <p role="status">{checkout.paid_at ? L("お支払いを確認しました。")
            : checkout.expired ? L("この支払い画面の受付は終了しました。")
            : L("お支払いを確認中です。")}</p>
          <p>{L("総額")} {formatUsdCents(checkout.total_cents)}</p>
          {/* 次に何をすればよいかを状態ごとに示す（本番点検 12/22：確認中のまま行き先がなかった）。 */}
          {checkout.paid_at ? <p className="text-sm text-slate-300">{L("依頼はコーチに届きます。回答が届いたら通知でお知らせします。")}</p>
            : checkout.expired ? <p className="text-sm text-slate-300">{L("お支払いは行われていません。申し込む場合は、コーチを選んでもう一度お申し込みください。")}</p>
            : <p className="text-sm text-slate-300">{L("お支払いを済ませた場合は、確認まで少しかかることがあります。支払い画面を閉じた場合は、お支払いは行われていません。")}</p>}
          {waiting && attempt >= checkoutPollLimit ? (
            <Button type="button" variant="secondary" onClick={() => setAttempt(0)}>{L("もう一度お支払いを確認する")}</Button>
          ) : null}
        </div>
      ) : null}
      <div className="flex flex-col gap-2">
        {checkout?.paid_at ? <Link href="/me/coaching/requests" className="text-blue-400 underline">{L("添削の履歴を見る")}</Link> : null}
        <Link href="/coaching" className="text-blue-400 underline">{checkout?.paid_at ? L("コーチ") : L("コーチを選んで申し込む")}</Link>
      </div>
    </div>
  );
}
