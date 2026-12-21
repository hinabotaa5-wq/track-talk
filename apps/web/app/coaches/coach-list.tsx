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
import type { PublicCoach } from "@/lib/types";
import { useEffect, useState } from "react";

// スタンダードの一覧なので、価格はコーチのいま有効なスタンダード価格を出す（本体 #1052）。
// 古い API（review_price_yen が無い）では従来どおり、公開中の非・動画添削プランの価格を出し、なければ価格行を出さない。
// 価格の通貨は特集トップと同じ判定（本体 #2199）：米国居住、または未ログイン・未申告の英語表示は米国見積もりのドル（税別）。表示だけ。
function coachPrice(coach: PublicCoach, country: "JP" | "US", priceCountry: "JP" | "US"): string | null {
  if (coach.prices) return listQuoteDisplay(coach.prices, "standard", country, priceCountry).label;
  if (typeof coach.review_price_yen === "number") return formatDisplayPrice(coach.review_price_yen);
  const prices = (coach.plans ?? []).filter((plan) => plan.published && plan.service_type !== "video_review").map((plan) => plan.price_yen);
  if (prices.length === 0) return null;
  const minimum = Math.min(...prices);
  return `${formatDisplayPrice(minimum)}${prices.some((price) => price !== minimum) ? L("〜") : ""}`;
}

export function CoachList({ onSettled }: { onSettled?: () => void }) {
  const [coaches, setCoaches] = useState<PublicCoach[] | null>(null);
  const [error, setError] = useState("");
  const { token } = useAuth();
  const { country, priceCountry } = usePriceCountries(token);

  useEffect(() => {
    let cancelled = false;
    apiFetch<{ coaches: PublicCoach[] }>("/v1/coaches")
      .then((d) => {
        if (cancelled) return;
        setCoaches(d.coaches);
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
  // 並びは API の公平なローテーションのまま。種目の絞り込みは置かない（本体 #991）。
  const shown = coaches;

  return (
    <div className="space-y-3">
      {shown.length === 0 ? <p className="text-sm text-slate-200">{L("まだいません")}</p> : null}
      {shown.length > 0 ? (
        <ul className="grid grid-cols-2 gap-3">
          {shown.map((c) => {
            const price = coachPrice(c, country, priceCountry);
            const notice = c.prices ? listQuoteDisplay(c.prices, "standard", country, priceCountry).notice : null;
            const displayName = coachDisplayText(c.name, c.name_en);
            const flag = countryFlagEmoji(c.country_code);
            const kana = coachKanaReading(c.name_kana);
            return (
            <li id={`coach-${c.id}`} key={c.id} className="min-w-0">
              <div className="app-card flex h-full flex-col items-center gap-3 border border-transparent p-4 text-center text-sm transition-all hover:border-blue-400/50 hover:shadow-md focus-visible:outline-2 focus-visible:outline-blue-400">
                <CoachAvatar url={c.photo_url} name={displayName} size={80} />
                <div className="w-full min-w-0 space-y-1 break-words">
                  {/* 名前の読み（本体 #1386、設定は運営のみ #1888）。日本語表示で読みが設定されたコーチだけ。読みの中心は国旗を除いた名前の中心（本体 #1404）。 */}
                  <CoachNameWithKana as="p" nameClassName="font-bold text-white" flag={flag} name={displayName ?? L("名前なし")} kana={kana} gapClassName="gap-y-1" centered />
                  <p className="text-xs text-slate-200">{c.events.map((e) => coachEventLabels[e]).join(L("、"))}</p>
                  {/* 1回プランの受付状態（本体 #932）。受付停止中も一覧から外さず、表示だけで区別する。 */}
                  <p className={`text-xs font-bold ${c.on_duty ? "text-blue-400" : "text-red-400"}`}>{c.on_duty ? L("受付中") : L("受付停止中")}</p>
                  {/* 本人確認済みのバッジ（本体 #1155）。小さなピルで出す（#1199）。未確認のコーチ・表示フラグがオフのときは何も出さない。 */}
                  {coachIdentityVerified(c.identity_verifier) ? <p data-testid="coach-identity-verified-badge" className="mx-auto w-fit rounded-full border border-emerald-400/40 bg-emerald-500/10 px-2 py-0.5 text-xs font-bold text-emerald-300">{L("本人確認済み")}</p> : null}
                  {price ? <p className="font-semibold text-blue-300">{price}</p> : null}
 {notice ? <p className="text-xs text-slate-300">{notice}</p> : null}
                </div>
              </div>
            </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
