"use client";
import Link from "next/link";
import { useResidenceCountry } from "@/components/us-legal-consent";
import { LoadedReferralCard } from "@/components/coaching-referral";
import { L } from "@/lib/i18n";

import { SellerNote } from "@/components/seller-note";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { couponItems, couponLabel, type CouponAccount, type CouponSummary } from "@/lib/coaching-coupons";
import { formatDateTime } from "@/lib/format";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useCallback, useEffect, useState } from "react";

// クーポン専用の画面（本体 #1909）。URL は既存リンク・通知リンク先の互換のため /me/coaching/tickets のまま。

// CouponBalance は、紹介特典のクーポンの枚数といちばん早い失効日。
function CouponBalance({ coupons }: { coupons: CouponSummary }) {
  const items = couponItems(coupons);
  const count = coupons.items?.length ?? coupons.available;
  return (
    <section className="space-y-2 rounded-xl border border-white/20 bg-white/5 p-3 text-sm" aria-label={L("クーポンの残り")}>
      <p className="font-semibold">{L("クーポンの残り {n} 枚", { n: count })}</p>
      <ul className="space-y-2">
        {items.map((coupon) => (
          <li key={coupon.id ?? "legacy"}>
            <p>{couponLabel(coupon)}</p>
            {coupon.expires_at ? <p className="text-xs">{L("有効期限 {v0}", { v0: formatDateTime(coupon.expires_at) })}</p> : null}
            <p className="text-xs">{coupon.kind === "fixed" ? L("クーポンは3,000円以上の申込みで使えます") : L("最低利用額・割引上限なし")}</p>
          </li>
        ))}
      </ul>
      {(coupons.pending?.length ?? 0) > 0 ? <div className="space-y-1">
        <p className="font-semibold">{L("付与待ち {n} 枚", { n: coupons.pending?.length })}</p>
        {(coupons.pending ?? []).map((coupon) => <p key={coupon.id} className="text-xs">{couponLabel(coupon)} · {L("コーチの回答返却と回答期限48時間の経過後に使えるようになります。有効化から6か月有効です。")}</p>)}
      </div> : null}
      {(coupons.offset_yen ?? 0) > 0 ? <p className="text-xs">{L("相殺残高 ¥{v0}（次に紹介クーポンを使うとき、割引額から差し引かれます。割引額が相殺残高以下のときは割引0円でクーポンが消費されます）", { v0: coupons.offset_yen?.toLocaleString("ja-JP") })}</p> : null}
      {(coupons.offset_usd_cents ?? 0) > 0 ? <p className="text-xs">{L("相殺残高 ${v0}（次に紹介クーポンを使うとき、割引額から差し引かれます）", { v0: ((coupons.offset_usd_cents ?? 0) / 100).toFixed(2) })}</p> : null}
      <p className="text-xs">{L("本人のみ・1回の申込みに1枚まで・現金への払戻しなし・紹介コードの割引とは併用不可")}</p>
      {count > 0 ? (
        <Link href="/coaching" className="inline-block text-xs text-blue-300 underline">{L("コーチを選んでクーポンを使う")}</Link>
      ) : (
        <Link href="/referral" className="inline-block text-xs text-blue-300 underline">{L("紹介でクーポンをもらう方法")}</Link>
      )}
    </section>
  );
}

function CouponsPage() {
  const { session, token, loading } = useAuth();
  const residenceCountry = useResidenceCountry(token);
  const router = useRouter();
  const params = useSearchParams();
  // 本体 #1108：残高は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す（#1011 の方式に揃える）。
  const userKey = token ? session?.user?.id ?? token : null;
  const [loaded, setLoaded] = useState<{ key: string | null; summary: CouponAccount | null }>({ key: null, summary: null });
  const [errorLoaded, setErrorLoaded] = useState<{ key: string | null; message: string }>({ key: null, message: "" });
  const summary = userKey && loaded.key === userKey ? loaded.summary : null;
  const error = userKey && errorLoaded.key === userKey ? errorLoaded.message : "";

  const load = useCallback(async () => {
    if (!userKey) return;
    const data = await apiFetch<CouponAccount>("/v1/me/coaching/coupons", { token });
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
      {summary.coupons ? <CouponBalance coupons={summary.coupons} /> : null}
      <LoadedReferralCard token={token} />
    </> : null}
  </div>;
}

export default function Page() { return <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}><CouponsPage /></Suspense>; }
