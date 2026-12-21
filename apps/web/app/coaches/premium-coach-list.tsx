"use client";
import { listQuoteDisplay } from "@/lib/base-price";
import { useAuth } from "@/components/auth-provider";
import { usePriceCountries } from "@/components/us-legal-consent";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { CoachAvatar } from "@/components/coach-photo";
import { CoachNameWithKana } from "@/components/coach-name-kana";
import { apiFetch } from "@/lib/api";
import { formatDisplayPrice } from "@/lib/format";
import { coachEventLabels } from "@/lib/coach-recruit";
import { coachDisplayText, coachIdentityVerified, coachKanaReading, countryFlagEmoji } from "@/lib/coach-display";
import { maxPremiumVideos, premiumKindLabels, premiumKinds, premiumRequestHref } from "@/lib/premium";
import type { PublicCoach } from "@/lib/types";
import Link from "next/link";
import { useEffect, useState } from "react";

// コーチ一覧のプレミアムタブ（本体 #1053）。プレミアム価格があるコーチだけを、その価格と一緒に出す。
// 価格は API の有効価格（premium_price_yen）をそのまま出す。受付停止中のコーチは一覧に残し、申込みの導線だけを止める。
export function PremiumCoachList({ onSettled }: { onSettled?: () => void }) {
  const [coaches, setCoaches] = useState<PublicCoach[] | null>(null);
  const [error, setError] = useState("");
  const { token } = useAuth();
  // 価格の通貨は特集トップと同じ判定（本体 #2199）。一覧に載せる条件（日本の見積もりが販売可）は変えない。
  const { country, priceCountry } = usePriceCountries(token);

  useEffect(() => {
    let cancelled = false;
    apiFetch<{ coaches: PublicCoach[] }>("/v1/coaches")
      .then((d) => {
        if (cancelled) return;
        setCoaches(d.coaches.filter((c) => (c.prices ? c.prices.premium?.JP?.available === true : typeof c.premium_price_yen === "number")));
        onSettled?.();
      })
      .catch(() => {
        if (cancelled) return;
        setError(L("読み込みに失敗しました"));
        onSettled?.();
      });
    return () => {
      cancelled = true;
    };
    // 初回の取得だけを知らせる。以後の再取得はない。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (error) return <p role="alert" className="text-sm text-red-400">{error}</p>;
  if (!coaches) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <div className="space-y-3">
      <p className="text-sm text-slate-200">
        {L("動画をテーマごとのグループ（{slots}など）に分けて、合わせて{max}本まで送れます。トレーニングの動画だけでも大丈夫です。コーチがグループごとに回答し、最後にまとめを返します。", {
          slots: premiumKinds.map((kind) => premiumKindLabels[kind]).join(L("、")),
          max: maxPremiumVideos,
        })}
      </p>
      {coaches.length === 0 ? <p className="text-sm text-slate-200">{L("まだいません")}</p> : (
        <ul data-testid="premium-coach-list" className="grid grid-cols-2 gap-3">
          {coaches.map((c) => {
            const displayName = coachDisplayText(c.name, c.name_en);
            const flag = countryFlagEmoji(c.country_code);
            const kana = coachKanaReading(c.name_kana);
            const quote = c.prices ? listQuoteDisplay(c.prices, "premium", country, priceCountry) : null;
            const body = (
              <>
                <CoachAvatar url={c.photo_url} name={displayName} size={80} />
                <div className="w-full min-w-0 space-y-1 break-words">
                  {/* 名前の読み（本体 #1386、設定は運営のみ #1888）。日本語表示で読みが設定されたコーチだけ。読みの中心は国旗を除いた名前の中心（本体 #1404）。 */}
                  <CoachNameWithKana as="p" nameClassName="font-bold text-white" flag={flag} flagTestID={false} name={displayName ?? L("名前なし")} kana={kana} gapClassName="gap-y-1" centered />
                  <p className="text-xs text-slate-200">{c.events.map((e) => coachEventLabels[e]).join(L("、"))}</p>
                  <p className={`text-xs font-bold ${c.on_duty ? "text-blue-400" : "text-red-400"}`}>{c.on_duty ? L("受付中") : L("受付停止中")}</p>
                  {/* 本人確認済みのバッジ（本体 #1155）。小さなピルで出す（#1199）。未確認のコーチ・表示フラグがオフのときは何も出さない。 */}
                  {coachIdentityVerified(c.identity_verifier) ? <p data-testid="coach-identity-verified-badge" className="mx-auto w-fit rounded-full border border-emerald-400/40 bg-emerald-500/10 px-2 py-0.5 text-xs font-bold text-emerald-300">{L("本人確認済み")}</p> : null}
                  <p className="font-semibold text-blue-300">{quote ? quote.label : formatDisplayPrice(c.premium_price_yen ?? 0)}</p>
 {quote?.notice ? <p className="text-xs text-slate-300">{quote.notice}</p> : null}
                </div>
              </>
            );
            return (
              <li key={c.id} className="min-w-0">
                {c.on_duty ? (
                  <Link href={premiumRequestHref(c.id)} className="app-card flex h-full flex-col items-center gap-3 border border-transparent p-4 text-center text-sm transition-all hover:border-blue-400/50 hover:shadow-md focus-visible:outline-2 focus-visible:outline-blue-400">
                    {body}
                  </Link>
                ) : (
                  <div aria-disabled="true" className="app-card flex h-full flex-col items-center gap-3 p-4 text-center text-sm opacity-60">{body}</div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
