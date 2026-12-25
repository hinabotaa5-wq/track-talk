import { apiFetch } from "@/lib/api";
import { baseAmountText } from "@/lib/base-price";
import { coachDisplayFieldText, coachDisplayText } from "@/lib/coach-display";
import type { Locale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { coachingTitleEn } from "@/lib/metadata-en";
import type { PublicCoach } from "@/lib/types";

// 公開 API の同梱データだけを使う。ブラウザ用のモジュールキャッシュはリクエスト間で共有しない。
export async function publicPreview(locale: Locale) {
  const data = await apiFetch<{ coaches?: PublicCoach[] }>("/v1/coaching/featured-coaches", {
    signal: AbortSignal.timeout(3000),
  }).catch(() => null);
  if (!data?.coaches?.length) return null;
  const english = locale === "en";
  const label = (ja: string) => english ? en[ja] : ja;
  return { coaches: data.coaches, preview: (
    <section data-coaching-preview="" lang={locale} className="mx-auto max-w-md space-y-5 pb-8">
      <h1 className="text-2xl font-bold">{english ? coachingTitleEn : "動画で陸上フォーム診断"}</h1>
      {data.coaches.map((coach) => {
        // 未ログイン英語で米国の標準見積もりが無い場合は、特集画面と同様に円で表示。
        const us = coach.prices?.standard?.US;
        const country = english && us?.available && us.currency === "USD" ? "US" : "JP";
        const price = (plan: "standard" | "premium") => {
          const quote = coach.prices?.[plan]?.[country];
          if (quote?.available && quote.currency === "USD") {
            return label("{price}（税別）").replace("{price}", "$" + baseAmountText(quote));
          }
          const yen = coach.prices ? (quote?.available ? quote.amount_minor : null)
            : plan === "standard" ? coach.review_price_yen : coach.premium_price_yen;
          return typeof yen === "number" ? label("{price}（税込）").replace("{price}", "¥" + yen.toLocaleString("ja-JP")) : null;
        };
        const standard = price("standard");
        const premium = price("premium");
        const paused = label("受付停止中");
        const accepting = label("受付中");
        const standardState = !coach.on_duty || coach.standard_available === false || !standard
          ? paused : coach.capacity_full ? label("現在は満杯です") : accepting;
        const premiumState = !coach.on_duty ? paused : coach.capacity_full
          ? label("スタンダードは満杯です。プレミアムは開始まで待つ場合があります") : accepting;
        return (
          <article key={coach.id} className="space-y-2 break-words rounded-xl border border-slate-500 p-4">
            <h2 className="text-lg font-bold">{coachDisplayText(coach.name, coach.name_en, locale)}</h2>
            <p className="whitespace-pre-line">{coachDisplayFieldText(coach.achievements, coach.achievements_en, locale)}</p>
            <p>{label("スタンダード")} {standard ?? label("価格未確定・販売不可")} · {standardState}</p>
            {premium && <p>{label("プレミアム")} {premium} · {premiumState}</p>}
          </article>
        );
      })}
    </section>
  ) };
}
