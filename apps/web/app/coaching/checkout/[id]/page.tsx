"use client";

import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { useLocale } from "@/components/locale-provider";
import { PageLoading } from "@/components/page-loading";
import { apiErrorText, apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";
import { formatUsdCents } from "@/lib/us-tax-quote";

type Checkout = { paid_at: string | null; total_cents: number; expired: boolean };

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
  }, [id, token]);

  if (sessionLoading || !session || result?.id !== id) return <PageLoading label={L("読み込み中...")} />;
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
        </div>
      ) : null}
      <Link href="/coaching" className="text-blue-400 underline">{L("コーチ")}</Link>
    </div>
  );
}
