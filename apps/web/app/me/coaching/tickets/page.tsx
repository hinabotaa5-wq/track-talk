"use client";
import Link from "next/link";
import { useResidenceCountry } from "@/components/us-legal-consent";
import { LoadedReferralCard } from "@/components/coaching-referral";
import { L } from "@/lib/i18n";

import { SellerNote } from "@/components/seller-note";
import { TicketBalance } from "@/components/ticket-balance";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import type { CouponSummary, TicketSummary } from "@/lib/coaching-tickets";
import { displayCouponAmount, formatDateTime } from "@/lib/format";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useCallback, useEffect, useState } from "react";

// クーポンの画面（運営者決定 2026-12-05、本体 #1267）。チケット販売は終了（本体 #1031）だが、
// 無料チケット等の発行済み残高を持つ人がいるため、残高が1枚以上あるときはチケット残りも出す（本体 #1876）。
// 購入履歴・販売終了文・購入の導線は置かない。URLと取得は従来どおり。

// CouponBalance は、紹介特典のクーポンの枚数といちばん早い失効日。
function CouponBalance({ coupons }: { coupons: CouponSummary }) {
  return (
    <section className="space-y-1 rounded-xl border border-white/20 bg-white/5 p-3 text-sm" aria-label={L("クーポンの残り")}>
      <p className="font-semibold">{L("¥{v0}クーポンの残り {n}枚", { v0: displayCouponAmount(coupons.amount_yen), n: coupons.available })}</p>
      {coupons.available > 0 && coupons.next_expires_at ? (
        <p className="text-xs text-slate-200">{L("いちばん早い有効期限：{v0}。過ぎると使えなくなります。", { v0: formatDateTime(coupons.next_expires_at) })}</p>
      ) : null}
      <p className="text-xs text-slate-300">{L("¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。")}</p>
      <p className="text-xs text-slate-300">{L("¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。")}</p>
      {coupons.available > 0 ? (
        <Link href="/coaching" className="inline-block text-xs text-blue-300 underline">{L("コーチを選んでクーポンを使う")}</Link>
      ) : (
        <Link href="/referral" className="inline-block text-xs text-blue-300 underline">{L("紹介でクーポンをもらう方法")}</Link>
      )}
    </section>
  );
}

function TicketsPage() {
  const { session, token, loading } = useAuth();
  const residenceCountry = useResidenceCountry(token);
  const router = useRouter();
  const params = useSearchParams();
  // 本体 #1108：残高は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す（#1011 の方式に揃える）。
  const userKey = token ? session?.user?.id ?? token : null;
  const [loaded, setLoaded] = useState<{ key: string | null; summary: TicketSummary | null }>({ key: null, summary: null });
  const [errorLoaded, setErrorLoaded] = useState<{ key: string | null; message: string }>({ key: null, message: "" });
  const summary = userKey && loaded.key === userKey ? loaded.summary : null;
  const error = userKey && errorLoaded.key === userKey ? errorLoaded.message : "";

  const load = useCallback(async () => {
    if (!userKey) return;
    const data = await apiFetch<TicketSummary>("/v1/me/coaching/tickets", { token });
    setLoaded({ key: userKey, summary: data });
    setErrorLoaded({ key: userKey, message: "" });
  }, [token, userKey]);

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${encodeURIComponent("/me/coaching/tickets" + (params.toString() ? `?${params}` : ""))}`);
  }, [loading, session, router, params]);

  useEffect(() => {
    if (!token || !userKey) return;
    let alive = true;
    const run = () => {
      void load().catch((err) => {
        if (alive) setErrorLoaded({ key: userKey, message: err instanceof ApiRequestError ? err.message : L("読み込めませんでした") });
      });
    };
    const refresh = () => { if (document.visibilityState === "visible") run(); };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1011 と同じ契機）。
    const restored = (event: PageTransitionEvent) => { if (event.persisted) run(); };
    run();
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      alive = false;
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey, load]);

  if (loading || !session) return <PageLoading screen label={L("読み込み中...")} />;
  return <div className="mx-auto max-w-md space-y-5">
    <h1 className="text-2xl font-bold">{L("クーポン")}</h1>
    <SellerNote residenceCountry={residenceCountry} />
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    <Button type="button" onClick={() => void load().catch(() => setErrorLoaded({ key: userKey, message: L("読み込めませんでした") }))}>{L("クーポン情報を再読み込み")}</Button>
    {summary ? <>
      {summary.balance.available >= 1 || summary.balance.reserved >= 1 ? <TicketBalance summary={summary} /> : null}
      {summary.coupons ? <CouponBalance coupons={summary.coupons} /> : null}
      <LoadedReferralCard token={token} />
    </> : null}
  </div>;
}

export default function Page() { return <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}><TicketsPage /></Suspense>; }
