"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { useAuth } from "@/components/auth-provider";

import { CoachAvatar } from "@/components/coach-photo";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { CoachDemoVideos, CoachOfferItems } from "@/components/coach-offer-view";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { displayPriceAmount, formatDisplayPrice } from "@/lib/format";
import { coachOfferExtrasHidden } from "@/lib/coach-offer";
import { getCoachDetailPreview } from "@/lib/coach-detail-preview";
import { coachingServiceLabels } from "@/lib/coaching-plan";
import { coachEventLabels } from "@/lib/coach-recruit";
import { couponCount, ticketKindCounts, type TicketKind, type TicketSummary } from "@/lib/coaching-tickets";
import { reviewPriceYen } from "@/lib/review-pricing";
import { coachDisplayText, coachIdentityVerifiedText, coachKanaReading, coachRecordPillText, countryFlagEmoji } from "@/lib/coach-display";
import type { PublicCoach } from "@/lib/types";
import { CreditCard, Gift, Ticket, Trophy, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { Suspense, useEffect, useState, useSyncExternalStore } from "react";

type ReviewEntry = { key: "card" | "coupon" | TicketKind; Icon: LucideIcon; label: string; note?: string; href?: string; enabled: boolean };

// どのプランの文脈で開いたか（本体 #694）。継続プランは休眠させたので（本体 #1007）、
// クエリが tab=support でもつねにスタンダード（動画添削）の文脈とし、継続プランの節（CoachServicePlans）は描画しない。
// 詳細の中に切り替えは置かない。
type PlanContext = "video";

export default function CoachDetailPage() {
  return (
    <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}>
      <CoachDetailRoute />
    </Suspense>
  );
}

function CoachDetailRoute() {
  const { id } = useParams<{ id: string }>();
  const context: PlanContext = "video";
  return <CoachDetail key={id} id={id} context={context} />;
}

// ¥500クーポンの額面（入口の名前に出す額。英語表示ではドルに換算して出す、本体 #1085 補足2）。
const couponFaceYen = 500;
const subscribeToPreview = () => () => {};
const noServerPreview = () => undefined;

// 動画添削の受付状態。ログイン済みのときだけ nominees（受付中のコーチだけが返る正本）で確かめる。
// 未ログイン、または受付状態の取得に失敗した場合は有効なまま出す（最終確認は申込フロー側が担う）。
type Availability = "available" | "unavailable" | "unknown";

function CoachDetail({ id, context }: { id: string; context: PlanContext }) {
  const preview = useSyncExternalStore(subscribeToPreview, () => getCoachDetailPreview(id), noServerPreview);
  const [result, setResult] = useState<{ coach: PublicCoach | null } | { error: true }>();
  const { token } = useAuth();
  const [availability, setAvailability] = useState<Availability>("unknown");
  const [ticketSales, setTicketSales] = useState<{ token: string; counts: Record<TicketKind, number> | null; coupons: number | null }>();

  useEffect(() => {
    let cancelled = false;
    apiFetch<PublicCoach>(`/v1/coaches/${encodeURIComponent(id)}`)
      .then((coach) => {
        if (!cancelled) setResult({ coach });
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setResult(error instanceof ApiRequestError && error.status === 404 && error.code === "coach_not_public"
            ? { coach: null }
            : { error: true });
        }
      });
    return () => { cancelled = true; };
  }, [id]);

  const coach = result && "coach" in result ? result.coach : preview;
  const eventsKey = coach?.events.join(",");
  const coachID = coach && "id" in coach ? coach.id : undefined;
  const videoContext = context === "video";

  useEffect(() => {
    // 受付状態は動画添削の入口にだけ使う。サポート文脈では節を出さないので取りに行かない。
    if (!videoContext || !token || !coachID || !eventsKey) return;
    let cancelled = false;
    const events = eventsKey.split(",");
    Promise.all(events.map((event) =>
      apiFetch<{ coaches: { id: string }[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(event)}`, { token })
        .then((r): { id: string }[] => r.coaches)
        // 取得に失敗した種目は判定に使わない。全種目で失敗したら有効なままにする。
        .catch((): { id: string }[] | null => null),
    )).then((results) => {
      if (cancelled) return;
      if (results.every((list) => list === null)) return;
      setAvailability(results.some((list) => (list ?? []).some((c) => c.id === coachID)) ? "available" : "unavailable");
    });
    return () => { cancelled = true; };
  }, [videoContext, token, coachID, eventsKey]);

  useEffect(() => {
    // チケット・クーポンの要約は動画添削の入口にだけ使う。
    if (!videoContext || !token || !coachID) return;
    let cancelled = false;
    apiFetch<TicketSummary>("/v1/me/coaching/tickets", { token })
      .then((data) => {
        if (!cancelled) setTicketSales({ token, counts: ticketKindCounts(data), coupons: data.coupons ? couponCount(data) : null });
      })
      .catch(() => {
        if (!cancelled) setTicketSales(undefined);
      });
    return () => { cancelled = true; };
  }, [videoContext, token, coachID]);

  const displayName = coach ? coachDisplayText(coach.nickname, coach.nickname_en) : null;
  const kana = coach ? coachKanaReading(coach.nickname) : null;
  const flag = coach ? countryFlagEmoji(coach.country_code) : "";
  const displayBestRecord = coach ? coachRecordPillText(coach) : null;
  const identityText = coach ? coachIdentityVerifiedText(coach.identity_verifier) : null;
  const displayAchievements = coach ? coachDisplayText(coach.achievements, coach.achievements_en) : null;
  const displayHitokoto = coach ? coachDisplayText(coach.hitokoto, coach.hitokoto_en) : null;
  const achievementLines = displayAchievements ? displayAchievements.split("\n").map((line) => line.trim()).filter(Boolean) : [];
  const ctaHref = `/coaching/new?coach=${encodeURIComponent(id)}`;
  const ctaEnabled = availability !== "unavailable";
  // 種別ごとの残り。未ログイン・取得失敗・古い API では枚数を出さない（#684 と同じく、取れなくても入口は出す）。
  const loaded = ticketSales && ticketSales.token === token ? ticketSales : null;
  const counts = loaded?.counts ?? null;
  const coupons = loaded?.coupons ?? null;
  // 動画添削の入口（本体 #687、#1031）：単発・¥500クーポン。チケットの販売は終了したので、
  // 発行済みのチケットが残っている人にだけチケットの入口を出す（購入画面への導線は置かない）。
  const couponZero = coupons === 0;
  const ticketKind: TicketKind | null = counts ? (counts.reward >= 1 ? "reward" : counts.normal >= 1 ? "normal" : null) : null;
  const entries: ReviewEntry[] = [
    { key: "card", Icon: CreditCard, label: L("単発"), note: formatDisplayPrice(coach?.review_price_yen ?? reviewPriceYen), href: `${ctaHref}&pay=card`, enabled: ctaEnabled },
    {
      key: "coupon", Icon: Gift, label: L("¥{v0}クーポン", { v0: displayPriceAmount(couponFaceYen) }),
      note: coupons !== null ? L("残り {n} 枚", { n: coupons }) : undefined,
      // クーポンが0枚（枚数が取れている場合）なら紹介の手順ページ（/referral）へ。受付停止中のコーチでもこの場合だけは押せる。
      href: couponZero ? "/referral" : `${ctaHref}&pay=coupon`,
      enabled: couponZero || ctaEnabled,
    },
    ...(counts && ticketKind ? [{
      key: ticketKind, Icon: Ticket, label: L("チケット"),
      note: L("残り {n} 枚", { n: counts.normal + counts.reward }),
      href: `${ctaHref}&pay=${ticketKind}`,
      enabled: ctaEnabled,
    }] : []),
  ];

  return (
    <div className="mx-auto max-w-md space-y-6">
      {result && "error" in result ? <p role="alert" className="text-sm text-red-400">{L("コーチの詳細を読み込めませんでした")}</p> : coach === undefined ? <PageLoading screen label={L("読み込み中...")} /> : coach === null ? <p className="text-sm text-slate-200">{L("このコーチは現在公開されていません。")}</p> : <>
        <section className="glass space-y-4 rounded-2xl border border-white/20 bg-white/10 p-4 text-sm" aria-label={L("コーチのプロフィール")}>
          <div className="flex items-start gap-4">
            <CoachAvatar url={coach.photo_url} name={displayName} size={112} />
            <div className="min-w-0 flex-1 space-y-1.5 break-words">
              <h1 className="text-2xl font-bold text-white">{flag ? <span aria-hidden="true" data-testid="coach-flag">{flag} </span> : null}{displayName ?? L("名前なし")}</h1>
              {/* 名前の読み（本体 #1386）。日本語表示で対応表にあるコーチだけ。 */}
              {kana ? <p data-testid="coach-kana" className="text-xs text-slate-300">{kana}</p> : null}
              {coach.events.length ? <ul className="flex flex-wrap gap-1.5" aria-label={L("担当種目")}>
                {coach.events.map((event) => <li key={event} className="rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-200">{coachEventLabels[event]}</li>)}
              </ul> : null}
              {/* 本人確認の担い手（本体 #1155）。上の種目チップと同じピル枠で出す（#1199）。確認できているコーチ・表示フラグがオンのときだけ。 */}
              {identityText ? <p data-testid="coach-identity-verified" className="w-fit max-w-full break-words text-center rounded-full border border-emerald-400/40 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-semibold text-emerald-300">{identityText}</p> : null}
            </div>
          </div>
          <dl className="space-y-4">
            {displayBestRecord ? <div>
              <dt className="text-xs text-slate-300">{L("記録")}</dt>
              <dd className="mt-1 flex items-center gap-2 text-lg font-bold text-white"><Trophy className="size-5 shrink-0 text-amber-400" aria-hidden /><span className="break-words">{displayBestRecord}</span></dd>
            </div> : null}
            {achievementLines.length ? <div>
              <dt className="text-xs text-slate-300">{L("成績や指導経験")}</dt>
              <dd className="mt-1">
                <ul className="space-y-1.5">
                  {achievementLines.map((line, index) => <li key={index} className="border-l-2 border-blue-400/60 pl-2 break-words text-slate-100">{line}</li>)}
                </ul>
              </dd>
            </div> : null}
            {(coach.service_types ?? []).length ? <div>
              <dt className="text-xs text-slate-300">{L("担当サービス")}</dt>
              <dd className="whitespace-pre-wrap break-words text-slate-100">{(coach.service_types ?? []).map((service) => coachingServiceLabels[service]).join(L("・"))}</dd>
            </div> : null}
            {displayHitokoto ? <div>
              <dt className="text-xs text-slate-300">{L("ひとこと")}</dt>
              <dd className="whitespace-pre-wrap break-words text-slate-100">{displayHitokoto}</dd>
            </div> : null}
            {(coach.sns_urls ?? []).length ? <div>
              <dt className="text-xs text-slate-300">{L("SNS・ホームページ")}</dt>
              <dd className="mt-1 flex flex-wrap gap-1.5">
                {(coach.sns_urls ?? []).map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
              </dd>
            </div> : null}
          </dl>
        </section>
        {/* 動画添削文脈：動画添削の節だけ。サポートプランの節とチケットの購入導線（販売終了、本体 #1031）は描画しない。 */}
        {videoContext ? <>
        {/* 「このコーチの添削で得られるもの」（本体 #1086）。タイトルだけを固定4項目→追加項目の順に、申込みの入口の前に出す。追加項目は当面出さない（本体 #1234）。 */}
        <CoachOfferItems items={coachOfferExtrasHidden ? undefined : coach.offer_items} />
        <section className="space-y-3 text-sm" aria-labelledby="coach-video-review">
          {ctaEnabled ? null : <p className="mx-auto w-fit rounded-full border border-red-400/70 px-3 py-1 text-center text-sm font-semibold text-red-400">{L("現在は受付していません")}</p>}
          <h2 id="coach-video-review" className="text-lg font-bold">{L("フォーム添削や競技に関する悩み")}</h2>
          <p className="text-slate-200">{L("選択して下さい")}</p>
          <ul className={`grid ${entries.length === 3 ? "grid-cols-3" : "grid-cols-2"} gap-2`} aria-label={L("お支払い方法を選んで依頼する")}>
            {entries.map(({ key, Icon, label, note, href, enabled }) => {
              const body = <>
                <Icon className="size-5" aria-hidden />
                <span className="text-sm font-semibold">{label}</span>
                {note ? <span className="text-xs">{note}</span> : null}
              </>;
              const base = "flex min-h-20 w-full flex-col items-center justify-center gap-1 rounded-md px-2 py-2 text-center";
              return <li key={key} className="min-w-0" data-entry={key}>
                {enabled && href ? <Link
                  href={href}
                  className={`${base} bg-blue-600 text-pure-white transition active:scale-[0.98]`}
                >{body}</Link> : <span
                  aria-disabled="true"
                  className={`${base} cursor-not-allowed bg-white/10 text-slate-400`}
                >{body}</span>}
              </li>;
            })}
          </ul>
          <p className="text-slate-200">{L("申し込みが確定してから24時間以内に回答が来ます。")}</p>
        </section>
        {/* 見本動画（本体 #1086）。入口を下に押しやらないよう、入口の節の後に別の節で出す。0本なら出さない。当面は節自体を出さない（本体 #1234）。 */}
        {coachOfferExtrasHidden ? null : <CoachDemoVideos videos={coach.demo_videos} />}
        </> : null}
      </>}
    </div>
  );
}
