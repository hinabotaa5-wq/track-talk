"use client";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { CoachAvatar } from "@/components/coach-photo";
import { PageLoading } from "@/components/page-loading";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachDisplayText, coachIdentityVerifiedText, coachRecordPillText, countryFlagEmoji } from "@/lib/coach-display";
import { displayPriceAmount } from "@/lib/format";
import { coachEventLabels } from "@/lib/coach-recruit";
import { fixedOfferTitles } from "@/lib/coach-offer";
import { markLinkPending } from "@/lib/pending-link";
import { premiumRequestHref } from "@/lib/premium";
import type { PublicCoach } from "@/lib/types";
import { CoachSelfButton } from "../coaches/coach-self-button";
import { ReferralBanner } from "../coaches/referral-banner";

// コーチタブの特集ページ（本体 #985、表示の手直しは #991）。特集モードの間、/coaching の一覧の代わりに出す。特集の指定は API の DB が正本（本体 #1193）。
// 名前・写真・記録・種目・紹介文・実績・SNS はプロフィールデータから出し、コードに個人の固定文言を書かない。
// 固定の文は見出し文・流れ（スタンダード／プレミアムの各3ステップ）・得られるもの・固定 CTA だけ（すべて L() でキー化）。
// 並び（本体 #1054、#1204）：紹介バナー → 見出し文＋選手・コーチのボタン → コーチについて → スタンダードの流れ → プレミアムの流れ
// → このコーチの添削で得られるもの（プラン別）（＋下部固定 CTA）。
// 上部のスタンダード／プレミアムの切り替えは無くした（本体 #1054）。?tab=premium・?tab=support で開いても同じ内容を出す。
// コーチ一覧（coach-tabs.tsx）の切り替えは別物で、そちらはそのまま。よくある質問も #1054 で削除した（辞書のキーは残す）。
// 外すもの：コーチカードの2列一覧・種目チップの絞り込み。
// 特集コーチは複数にできる（本体 #1063。並びは featured-coaches.ts が API から取る）。
// 2人以上表示できるときは、プロフィール（写真〜SNS）だけを横スライドで切り替え、写真の上にドットで現在位置を出す。
// 流れの3ステップはページに1組だけ。固定 CTA（価格）は表示中のコーチに連動する。
// 初期表示は1時間ごとに交代する（本体 #1169）。特集の並びを基準に、エポック時の時間バケットの数だけ左へ回した並びで出す。
// 並びは取得完了時に1回だけ決め、開いている間は変えない。前回の表示は覚えない。
// 公開されていない（404）コーチはスライドから外す。1人だけのときはスライドもドットも出さず、従来の表示と同じ。

// 記録の欄は自由記入なので、区切り（改行・読点・スラッシュ・全角スラッシュ）でチップに分ける。
export function recordChips(text: string | null): string[] {
  return (text ?? "").split(/[\n、,，/／|｜]+/).map((part) => part.trim()).filter(Boolean);
}

// 特集コーチの並びを1時間ごとに回す（本体 #1169）。ずらし量は floor(エポックミリ秒 / 1時間) % 人数で、元の並びを左へ回す。
// 時間はエポック時（UTC 基準）で数え、利用者のタイムゾーンに依らない（JST では毎時00分が切り替わり）。乱数は使わない。
const rotationIntervalMs = 60 * 60 * 1000;
export function rotateFeaturedCoaches<T>(coaches: readonly T[], nowMs: number): T[] {
  const n = coaches.length;
  if (n < 2) return [...coaches];
  const offset = ((Math.floor(nowMs / rotationIntervalMs) % n) + n) % n;
  return [...coaches.slice(offset), ...coaches.slice(0, offset)];
}

type Loaded = { coaches: PublicCoach[] } | { error: true };

// 1人分の取得。公開されていない（404）ときは null（スライドから外す）、それ以外の失敗はそのまま投げる。
async function fetchFeaturedCoach(coachID: string): Promise<PublicCoach | null> {
  try {
    return await apiFetch<PublicCoach>(`/v1/coaches/${encodeURIComponent(coachID)}`);
  } catch (error) {
    if (error instanceof ApiRequestError && error.status === 404) return null;
    throw error;
  }
}

export function FeaturedCoachView({ coachIDs }: { coachIDs: readonly string[] }) {
  const [result, setResult] = useState<Loaded>();

  const idsKey = coachIDs.join(",");
  useEffect(() => {
    let cancelled = false;
    Promise.all(idsKey.split(",").map(fetchFeaturedCoach))
      .then((coaches) => {
        // 公開されていない（404）コーチを外してから、表示可能な人数で回す。時刻はここで1回だけ読み、以後は再計算しない（本体 #1169）。
        if (!cancelled) setResult({ coaches: rotateFeaturedCoaches(coaches.filter((coach): coach is PublicCoach => coach !== null), Date.now()) });
      })
      .catch(() => {
        if (!cancelled) setResult({ error: true });
      });
    return () => { cancelled = true; };
  }, [idsKey]);

  // 初回読み込み中は、通常一覧と同じくストップウォッチだけにする。
  if (!result) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <div className="mx-auto max-w-md space-y-6 pb-32">
      <ReferralBanner />
      <div className="flex items-center gap-2">
        <p data-testid="featured-lead" className="min-w-0 flex-1 text-base font-bold">{L("フォームや練習内容を診断してもらおう！")}</p>
        <CoachSelfButton />
      </div>
      <FeaturedContent result={result} />
    </div>
  );
}

// チケットの販売は終了した（本体 #1031）ので、「チケットを買う」は出さない。
// 受付中の固定 CTA（本体 #1041）。タップした瞬間から下部タブと同じ「画面を開いています」の幕（ScreenLoader）を出す。
// React 起動前のタップは data-pending-link／data-screen-loader を起動スクリプトと CSS が拾う。
// プレミアムだけ黒×ゴールドの高級仕様にする（本体 #1088）。スタンダードのクラスは変えない。大きさ・角丸・余白・太さ・タップ時の縮みは共通。
const premiumCtaClass = "flex min-h-11 flex-1 items-center justify-center rounded-md border border-[#C9A227] bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 text-sm font-semibold text-pure-white shadow-[inset_0_1px_0_rgba(255,215,120,0.45),0_2px_8px_rgba(0,0,0,0.35)] transition active:scale-[0.98]";
const standardCtaClass = "flex min-h-11 flex-1 items-center justify-center rounded-md bg-[#EF442D] px-3 text-sm font-semibold text-pure-white transition active:scale-[0.98]";

function FeaturedCtaLink({ href, premium, children }: { href: string; premium: boolean; children: ReactNode }) {
  const id = useId();
  return (
    <Link href={href} data-pending-link="" data-screen-loader="" onNavigate={() => markLinkPending(id, href)} className={premium ? premiumCtaClass : standardCtaClass}>
      {children}
    </Link>
  );
}

// プレミアムのラベルを最初のスペースで「名称」と「価格」に分け、名称を金、価格を白で描く（本体 #1088）。全体の文字列は従来どおり。
// ボタンは flex なので、間のスペースが消えないよう1つのインライン要素で包む。
function PremiumCtaLabel({ label }: { label: string }) {
  const at = label.indexOf(" ");
  if (at < 0) return <span><span className="tracking-[0.06em] text-[#E8C766]">{label}</span></span>;
  return (
    <span>
      <span className="tracking-[0.06em] text-[#E8C766]">{label.slice(0, at)}</span>
      {" "}
      <span className="text-pure-white">{label.slice(at + 1)}</span>
    </span>
  );
}

function FeaturedContent({ result }: { result: Loaded }) {
  // 表示中のコーチ。初期表示は回した並びの先頭（本体 #1169。前回の表示は保存・復元しない）。
  const [index, setIndex] = useState(0);
  if ("error" in result) return <p role="alert" className="text-sm text-red-400">{L("読み込みに失敗しました")}</p>;
  const coaches = result.coaches;
  if (!coaches.length) return <p className="text-sm text-slate-200">{L("このコーチは現在公開されていません。")}</p>;
  const current = Math.min(index, coaches.length - 1);
  const coach = coaches[current];

  // 固定 CTA の価格は、表示中の特集コーチのいま有効な価格（API の応答。本体 #1052／#1054）。古い API でスタンダード価格が無いときは価格を出さない。
  const standardLabel = typeof coach.review_price_yen === "number"
    ? L("スタンダード ¥{v0}", { v0: displayPriceAmount(coach.review_price_yen) })
    : L("スタンダード");
  // プレミアム価格がないコーチ（null・古い API で無い）はプレミアムボタンを出さず、スタンダードだけを全幅にする（本体 #1054）。
  const premiumLabel = typeof coach.premium_price_yen === "number"
    ? L("プレミアム ¥{v0}", { v0: displayPriceAmount(coach.premium_price_yen) })
    : null;
  const ctas = [
    { label: standardLabel, href: `/coaching/new?coach=${encodeURIComponent(coach.id)}&pay=card`, premium: false },
    ...(premiumLabel ? [{ label: premiumLabel, href: premiumRequestHref(coach.id), premium: true }] : []),
  ];
  const open = coach.on_duty;

  return (
    <>
      {coaches.length === 1 ? (
        <CoachProfile coach={coach} headingID="featured-about" />
      ) : (
        <CoachSlides coaches={coaches} current={current} onChange={setIndex} />
      )}

      <FeaturedSteps
        testID="featured-steps"
        heading={L("スタンダード")}
        steps={[L("動画を1本送るだけ"), L("コーチが動画を見て回答"), L("24時間以内に返却")]}
      />
      <FeaturedSteps
        testID="featured-premium-steps"
        heading={L("プレミアム")}
        steps={[L("テーマごとに動画を送るだけ（最大6本まで）"), L("コーチがまとめて見て診断"), L("24時間以内に回答とまとめを返却")]}
      />
      <FeaturedOfferItems />

      <div data-testid="featured-cta" className="glass fixed inset-x-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-20 border-t border-white/20 bg-white/10 p-3 md:bottom-0 md:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
        <div className="mx-auto flex max-w-md flex-col gap-2">
          {open ? null : <p className="text-center text-xs font-semibold text-red-400">{L("現在は受付を停止しています")}</p>}
          <div className="flex gap-2">
            {ctas.map((item) => open ? (
              <FeaturedCtaLink key={item.href} href={item.href} premium={item.premium}>
                {item.premium ? <PremiumCtaLabel label={item.label} /> : item.label}
              </FeaturedCtaLink>
            ) : (
              // 停止中のプレミアムは黒系の背景と薄い金の枠でスタンダードと区別する。文字は灰色のまま色分けしない（本体 #1088）。
              <span key={item.href} aria-disabled="true" className={item.premium
                ? "flex min-h-11 flex-1 cursor-not-allowed items-center justify-center rounded-md border border-[#C9A227]/40 bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 text-sm font-semibold text-slate-400"
                : "flex min-h-11 flex-1 cursor-not-allowed items-center justify-center rounded-md bg-white/10 px-3 text-sm font-semibold text-slate-400"}>
                {item.label}
              </span>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

// 流れの3ステップ（本体 #1054）。スタンダードとプレミアムで同じ3列の見た目にし、どちらの流れか小見出しで示す。
function FeaturedSteps({ testID, heading, steps }: { testID: string; heading: string; steps: string[] }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="space-y-2">
      <h2 id={id} className="text-sm font-bold text-slate-100">{heading}</h2>
      <ol data-testid={testID} className="grid grid-cols-3 gap-2 text-center text-xs">
        {steps.map((step, i) => (
          <li key={i} className="rounded-xl border border-white/15 bg-white/5 p-2">
            <span className="block text-base font-bold text-blue-300">{i + 1}</span>
            {step}
          </li>
        ))}
      </ol>
    </section>
  );
}

// このコーチの添削で得られるもの（本体 #1204）。流れの下に、スライドの外に1組だけ置く。
// タイトルだけをプラン別に出す（説明文・価格は書かない）。スタンダードのチップの見た目はコーチ詳細の CoachOfferItems に揃える。
// スタンダード：固定4項目だけ。コーチの追加項目は特集ページには出さない（2026-12-05 運営者指示）。
// プレミアム：動画6本・コメント・全体のまとめを、運営者指定の3タイトルで表示する（#1224）。
// プレミアムのチップは固定 CTA のプレミアムボタン（本体 #1088）と同じ黒×金にして、スタンダードより濃く見せる（2026-12-05 運営者指示）。
// プレミアム価格の有無・受付停止中でも、流れと同じく常に出す。見本動画は出さない。
const standardOfferChipClass = "max-w-full break-words rounded-lg border border-white/30 bg-white/5 px-3 py-1.5 text-slate-100";
const premiumOfferChipClass = "max-w-full break-words rounded-lg border border-[#C9A227] bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 py-1.5 font-semibold tracking-[0.04em] text-[#E8C766] shadow-[inset_0_1px_0_rgba(255,215,120,0.45),0_2px_8px_rgba(0,0,0,0.35)]";
function FeaturedOfferItems() {
  const id = useId();
  const plans = [
    { key: "standard", heading: L("スタンダード"), titles: fixedOfferTitles(), chipClass: standardOfferChipClass },
    {
      key: "premium",
      heading: L("プレミアム"),
      titles: [
        L("動画6本を見てもらえる"),
        L("レース・スタート・後半・練習内容のコメント"),
        L("全体のまとめ"),
      ],
      chipClass: premiumOfferChipClass,
    },
  ];
  return (
    <section data-testid="featured-offer-items" aria-labelledby={id} className="space-y-3 text-sm">
      <h2 id={id} className="text-sm font-bold text-slate-100">{L("このコーチの添削で得られるもの")}</h2>
      {plans.map((plan) => (
        <div key={plan.key} data-testid={`featured-offer-items-${plan.key}`} className="space-y-1.5">
          <h3 id={`${id}-${plan.key}`} className="text-xs font-bold text-slate-200">{plan.heading}</h3>
          <ul aria-labelledby={`${id}-${plan.key}`} className="flex flex-wrap gap-2">
            {plan.titles.map((title, i) => (
              <li key={`${i}-${title}`} className={plan.chipClass}>{title}</li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}

// プロフィール（写真・記録チップ・対応種目・「◯◯コーチについて」・ひとこと・実績・SNS）。スライドではここだけが切り替わる。
function CoachProfile({ coach, headingID }: { coach: PublicCoach; headingID: string }) {
  const name = coachDisplayText(coach.nickname, coach.nickname_en);
  const flag = countryFlagEmoji(coach.country_code);
  const records = recordChips(coachRecordPillText(coach));
  const achievements = (coachDisplayText(coach.achievements, coach.achievements_en) ?? "").split("\n").map((line) => line.trim()).filter(Boolean);
  const hitokoto = coachDisplayText(coach.hitokoto, coach.hitokoto_en);
  const events = coach.events.map((event) => coachEventLabels[event]).join(L("・"));
  const identityText = coachIdentityVerifiedText(coach.identity_verifier);

  return (
    <section aria-labelledby={headingID} className="space-y-3 text-sm">
      <div className="flex flex-col items-center gap-3">
        <CoachAvatar url={coach.photo_url} name={name} size={112} />
        <ul className="flex flex-wrap justify-center gap-1.5" aria-label={L("記録と対応種目")}>
          {records.map((record) => (
            <li key={record} className="rounded-full border border-amber-400/40 bg-amber-500/10 px-2.5 py-0.5 text-xs font-semibold text-amber-200">{record}</li>
          ))}
          {events ? <li className="rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-200">{L("対応種目 {v0}", { v0: events })}</li> : null}
        </ul>
        {/* 本人確認の担い手（本体 #1155）。上のチップと同じピル枠で出す（#1199）。確認できているコーチ・表示フラグがオンのときだけ。 */}
        {identityText ? <p data-testid="coach-identity-verified" className="max-w-full break-words text-center rounded-full border border-emerald-400/40 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-semibold text-emerald-300">{identityText}</p> : null}
      </div>
      <h2 id={headingID} className="text-lg font-bold">{flag ? <span aria-hidden="true" data-testid="coach-flag">{flag} </span> : null}{name ? L("{v0}コーチについて", { v0: name }) : L("コーチについて")}</h2>
      {hitokoto ? <p className="whitespace-pre-wrap break-words text-slate-100">{hitokoto}</p> : null}
      {achievements.length ? (
        <ul className="space-y-1.5" aria-label={L("成績や指導経験")}>
          {achievements.map((line, index) => <li key={index} className="border-l-2 border-blue-400/60 pl-2 break-words text-slate-100">{line}</li>)}
        </ul>
      ) : null}
      {(coach.sns_urls ?? []).length ? (
        <div className="flex flex-wrap gap-1.5">
          {(coach.sns_urls ?? []).map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
        </div>
      ) : null}
    </section>
  );
}

// 2人以上のときのプロフィールの横スライド（本体 #1063）。横スワイプ（スクロールスナップ）とドットのタップで切り替える。
// ドットはスライドの上（写真の上）に置く（運営者指示 2026-11-26）。
// 横に動くのはこの領域の中だけ（ページ全体は横スクロールしない）。表示していないスライドは読み上げ・フォーカスの対象から外す。
function CoachSlides({ coaches, current, onChange }: { coaches: PublicCoach[]; current: number; onChange: (index: number) => void }) {
  const scroller = useRef<HTMLDivElement>(null);
  const baseID = useId();

  // スワイプでスナップした位置から、表示中のコーチを決める。
  function handleScroll() {
    const el = scroller.current;
    if (!el || !el.clientWidth) return;
    const next = Math.min(coaches.length - 1, Math.max(0, Math.round(el.scrollLeft / el.clientWidth)));
    if (next !== current) onChange(next);
  }

  function show(next: number) {
    onChange(next);
    const el = scroller.current;
    if (el && typeof el.scrollTo === "function") el.scrollTo({ left: next * el.clientWidth, behavior: "smooth" });
  }

  return (
    <div data-testid="featured-slides" className="space-y-3">
      <div className="flex justify-center gap-2" data-testid="featured-dots">
        {coaches.map((coach, i) => (
          <button
            key={coach.id}
            type="button"
            onClick={() => show(i)}
            aria-label={L("{v0}人目のコーチを表示", { v0: i + 1 })}
            aria-current={i === current ? "true" : undefined}
            className="flex size-6 items-center justify-center"
          >
            <span className={`block size-2 rounded-full transition-colors ${i === current ? "bg-[#1f9fff]" : "bg-slate-400/50"}`} />
          </button>
        ))}
      </div>
      <div
        ref={scroller}
        onScroll={handleScroll}
        aria-label={L("コーチのプロフィール")}
        role="region"
        className="flex snap-x snap-mandatory items-start overflow-x-auto overscroll-x-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        {coaches.map((coach, i) => (
          <div key={coach.id} data-testid="featured-slide" aria-hidden={i !== current} inert={i !== current} className="w-full shrink-0 snap-start snap-always">
            <CoachProfile coach={coach} headingID={i === 0 ? "featured-about" : `${baseID}-about-${i}`} />
          </div>
        ))}
      </div>
    </div>
  );
}
