"use client";
import { LegalResidenceContext } from "@/components/purchase-legal-links";
import { formatQuote, formatQuoteNotice, formatUSDisplayPrice } from "@/lib/base-price";
import { currentLocale, englishLoaded, L } from "@/lib/i18n";

import Link from "next/link";
import { ChevronLeft, ChevronRight, Trophy } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { CoachAvatar } from "@/components/coach-photo";
import { CoachNameWithKana } from "@/components/coach-name-kana";
import { useAuth } from "@/components/auth-provider";
import { usePriceCountries } from "@/components/us-legal-consent";
import { PageLoading } from "@/components/page-loading";
import { CoachProofEntry, CoachSnsEntry } from "@/components/coach-sns-entry";
import { CoachPhotoStrip } from "@/components/coach-photo-strip";
import { loadFeaturedCoachDetails, loadFeaturedCoachIDsForCountry } from "@/lib/featured-coaches";
import { coachDisplayFieldText, coachDisplayText, coachIdentityVerifiedText, coachKanaReading, coachRecordLineBase, coachRecordPillText, countryFlagEmoji, fitCoachRecordLine, type CoachRecordLineFit } from "@/lib/coach-display";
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
// 固定の文は見出し文・流れ・得られるもの・固定 CTA だけ（すべて L() でキー化）。
// 並び（本体 #1054、#1204、#1247）：紹介バナー → 見出し文＋選手・コーチのボタン → コーチのプロフィール
// → 流れ（統一1組） → このコーチの診断で得られるもの（プラン別）（＋下部固定 CTA）。
// 上部のスタンダード／プレミアムの切り替えは無くした（本体 #1054）。?tab=premium・?tab=support で開いても同じ内容を出す。
// コーチ一覧（coach-tabs.tsx）の切り替えは別物で、そちらはそのまま。よくある質問はページ側
// （coaching-faq.tsx）から children で受け取り、コーチ1人分のパネル（プロフィール・流れ・
// 得られるもの・よくある質問）として横スクローラ1つで一体にスライドさせる（#1825。
// 別スクローラの scrollLeft 同期は上下が別れて見えるため全廃した）。
// 外すもの：コーチカードの2列一覧・種目チップの絞り込み。
// 特集コーチは複数にできる（本体 #1063。並びは featured-coaches.ts が API から取る）。
// 2人以上表示できるときは、プロフィール・流れ・得られるもの・よくある質問を一体で横スライドさせ、写真の上にドットで現在位置を出す。
// 固定 CTA（価格）は表示中のコーチに連動する。
// 初期表示は1時間ごとに交代する（本体 #1169）。特集の並びを基準に、エポック時の時間バケットの数だけ左へ回した並びで出す。
// ただしログイン中のコーチ本人が特集にいるときは、本人のスライドを初期表示にする（本体 #1183）。交代の並びを本人が先頭に来るまで循環的に回す。
// 並びは取得完了と認証確定の両方が揃ったときに1回だけ決め、開いている間は変えない。前回の表示は覚えない。
// 公開されていない（404）コーチはスライドから外す。1人だけのときはスライドもドットも出さず、従来の表示と同じ。

// 特集コーチの並びを1時間ごとに回す（本体 #1169）。ずらし量は floor(エポックミリ秒 / 1時間) % 人数で、元の並びを左へ回す。
// 時間はエポック時（UTC 基準）で数え、利用者のタイムゾーンに依らない（JST では毎時00分が切り替わり）。乱数は使わない。
const rotationIntervalMs = 60 * 60 * 1000;
export function rotateFeaturedCoaches<T>(coaches: readonly T[], nowMs: number): T[] {
  const n = coaches.length;
  if (n < 2) return [...coaches];
  const offset = ((Math.floor(nowMs / rotationIntervalMs) % n) + n) % n;
  return [...coaches.slice(offset), ...coaches.slice(0, offset)];
}

// ログイン中のコーチ本人を初期表示にする（本体 #1183）。交代後の並びを、本人が先頭に来るまで循環的に回す（本人の後ろは元の循環順のまま）。
// 本人がいない・並びにいない・1人以下のときは並びを変えない。入力の配列は変更しない。
export function rotateFeaturedCoachesToSelf<T extends { id: string }>(coaches: readonly T[], selfID: string | null): T[] {
  if (!selfID || coaches.length < 2) return [...coaches];
  const at = coaches.findIndex((coach) => coach.id === selfID);
  if (at <= 0) return [...coaches];
  return [...coaches.slice(at), ...coaches.slice(0, at)];
}

type Loaded = { coaches: PublicCoach[] } | { error: true };

export function FeaturedCoachView({ coachIDs, children, initialCoaches }: { initialCoaches?: PublicCoach[]; coachIDs: readonly string[]; children?: ReactNode }) {
  const { profile, session, token, loading: authLoading } = useAuth();
  // 申込み・並びの国（country＝申告居住国）と、価格の表示通貨の国（priceCountry）。
  // 未ログインの英語表示は米国の見積もり（ドル）を見せる。表示だけで、申込み・請求の国は country のまま。
  const { residence, country, priceCountry } = usePriceCountries(token);
  // 取得した結果（並びはまだ決めない）と、確定した結果を分けて持つ（本体 #1183）。
  const [fetched, setFetched] = useState<Loaded | undefined>(initialCoaches ? { coaches: initialCoaches } : undefined);
  const [determined, setDetermined] = useState<{ source: Loaded; result: Loaded }>();

  // A15: 米国居住では日次スナップショット順を API から取り直す。
  // 取得できないときは従来順に倒す (表示を止めない)。
  const [usOrder, setUsOrder] = useState<string[] | null>(null);
  const [usOrderFailed, setUsOrderFailed] = useState(false);
  useEffect(() => {
    if (country !== "US") return;
    let cancelled = false;
    loadFeaturedCoachIDsForCountry("US")
      .then((ids) => { if (!cancelled) setUsOrder(ids); })
      .catch(() => { if (!cancelled) setUsOrderFailed(true); });
    return () => { cancelled = true; };
  }, [country]);

  const idsKey = coachIDs.join(",");
  useEffect(() => {
    let cancelled = false;
    if (initialCoaches) return;
    loadFeaturedCoachDetails(idsKey.split(","))
      .then((coaches) => {
        // 公開されていない（404）コーチを外したものが取得結果。並びの確定は下の effect で行う。
        if (!cancelled) setFetched({ coaches });
      })
      .catch(() => {
        if (!cancelled) setFetched({ error: true });
      });
    return () => { cancelled = true; };
  }, [idsKey, initialCoaches]);

  // 並びの確定（本体 #1183）：取得完了と認証の確定（loading が false）の両方が揃ったときに1回だけ決める。
  // 認証が確定する前に交代だけの並びを一瞬でも出すと、本人の画面が切り替わる事故になるため、揃うまでは確定しない。
  // 取得エラーと、表示できるコーチが0人のときは、並びも CTA も無いので認証を待たず確定する（補足）。
  // 確定した後は、ログインし直しや時間の進行では並びを変えない（同じ取得結果には再確定しない）。
  /* eslint-disable react-hooks/set-state-in-effect -- 並びの確定は取得と認証の両方が揃った時点で1回だけ行う。描画中に決めると認証確定前の並びが見える事故になるため、effect で確定させる。 */
  useEffect(() => {
    if (!fetched || determined?.source === fetched) return;
    if ("error" in fetched || !fetched.coaches.length) {
      setDetermined({ source: fetched, result: fetched });
      return;
    }
    if (authLoading) return;
    // A15: 米国では日次順が届くまで確定しない。届いたら日次順をそのまま使い、
    // 1時間交代は適用しない。JP は従来どおり1時間交代。
    if (country === "US" && usOrder === null && !usOrderFailed) return;
    let ordered = fetched.coaches;
    if (country === "US" && usOrder !== null) {
      const rank = new Map(usOrder.map((id, i) => [id, i]));
      ordered = [...fetched.coaches].sort(
        (a, b) => (rank.get(a.id) ?? Number.MAX_SAFE_INTEGER) - (rank.get(b.id) ?? Number.MAX_SAFE_INTEGER),
      );
    } else {
      // 時刻はここで1回だけ読み、以後は再計算しない（本体 #1169）。
      ordered = rotateFeaturedCoaches(fetched.coaches, Date.now());
    }
    setDetermined({ source: fetched, result: { coaches: rotateFeaturedCoachesToSelf(ordered, profile?.id ?? session?.user?.id ?? null) } });
  }, [fetched, determined, authLoading, profile, session, country, usOrder, usOrderFailed]);
  /* eslint-enable react-hooks/set-state-in-effect */

  const result = determined && determined.source === fetched ? determined.result : initialCoaches ? fetched : undefined;

  // 本体 #1601：紹介バナーは、クーポンを使える申込みが実際に存在するときだけ出す。
  // 受付中（on_duty）で、標準・プレミアムのどちらかの価格が設定されたコーチが1人以上いる場合に限る。
  // 25%OFFクーポンは最低利用額がないので、旧固定額クーポンの「3,000円以上」の条件は外した（運営者決定 2026-12-19、穴調査 11-7・13-7）。
  // 取得エラー・0人・価格未設定（null・古いAPI）のコーチだけのときは出さない。判定は表示中のスライドによらない。
  const showReferralBanner = result !== undefined && !("error" in result) && result.coaches.some((coach) =>
    coach.on_duty && (typeof coach.review_price_yen === "number" || typeof coach.premium_price_yen === "number"));

  // 初回読み込み中（取得中・認証の確定待ち）は、通常一覧と同じくストップウォッチだけにする。バナーや見出し文も出さない。
  // FAQ（children）は初期 HTML に残すため描くが、読み込み表示の間は globals.css の規則で隠れる（#1825）。
  if (!result) return (<><PageLoading screen label={L("読み込み中...")} />{children}</>);

  return (
    // 上の隙間は main の py-6（24px）から -mt-2 で 8px 詰め、バナーから下全部を上げる（2026-12-10 運営者指示）（本体 #1506）。
    // 下の余白は付けない。パネル内のよくある質問が固定 CTA 分の pb-32 を持つ（運営者指示 2026-12-13）。
    <div className="mx-auto -mt-2 max-w-md space-y-6">
      {showReferralBanner ? <ReferralBanner /> : null}
      <div className="flex items-center justify-evenly gap-2 -mt-2">
        {/* 見出し文は枠なし。左に詰めず、見出しとアイコンの左・間・右を均等に空ける（12/05 運営者指示）。改行は2行に固定する。紹介バナーとの間は -mt-2 で 24px → 16px に詰める（下の間隔 24px は不変）（本体 #1274）。文字は 20px（text-xl）（本体 #1415）。 */}
        {/* 英語表示は1行目「Get your form and training」が 20px（Geist 太字で約257px）だと右の円ボタン2つ（56px×2＋間8px）に押されて3行に折れるため、
            画面幅に合わせて 15px → 16px（375px 以上）→ 18px（400px 以上）→ 20px（440px 以上）にして2行に収める。日本語は 20px のまま（本体 #2198）。 */}
        <h1 data-testid="featured-lead" className={`min-w-0 font-bold ${featuredLeadSizeClass()}`}>
          <span className="block">{L("フォームや練習内容を")}</span>
          <span className="block">{L("診断してもらおう！")}</span>
        </h1>
        {/* 特集ページの選手・コーチの円ボタンだけ 56px に大きくする。コーチ一覧は 44px のまま（本体 #1274）。 */}
        <CoachSelfButton large />
      </div>
      <LegalResidenceContext.Provider value={residence.country}>
        <FeaturedContent key={"error" in result ? "error" : result.coaches.map(c => c.id).join(",")} result={result} country={country} priceCountry={priceCountry}>{children}</FeaturedContent>
      </LegalResidenceContext.Provider>
    </div>
  );
}

// トップ見出しの文字の大きさ（本体 #2198）。日本語は従来どおり 20px（text-xl、本体 #1415）。
// 英語の1行目「Get your form and training」は Geist 太字で 20px だと約257px。見出しに使える幅は「画面幅 − 左右余白32 − 円ボタン120 − 間8」なので、
// 375px 未満（360px 級の Android、約200px）は 15px（約193px）、375px 以上（iPhone SE、約215px）は 16px（約206px）、
// 400px 以上（約240px）は 18px（約232px）、440px 以上（約280px）は 20px にする。320px 幅は 12px まで下げないと収まらないので対象外。
const featuredLeadEnglishSizeClass = "text-[15px] min-[375px]:text-base min-[400px]:text-lg min-[440px]:text-xl";
// 日本語の1行目「フォームや練習内容を」は 20px×10字＝200px で、360px 幅の見出し幅（約200px）とちょうど同じになり、
// Noto Sans JP などでは端数で「を」だけが3行目に落ちる（12/22 iPhone 幅点検）。文字は 20px のまま、字間を -0.025em（tracking-tight、約195px）詰めて2行に収める。
function featuredLeadSizeClass(): string {
  return currentLocale() === "en" && englishLoaded() ? featuredLeadEnglishSizeClass : "text-xl tracking-tight";
}

// 受付中の固定 CTA（本体 #1041）。タップした瞬間から下部タブと同じ「画面を開いています」の幕（ScreenLoader）を出す。
// React 起動前のタップは data-pending-link／data-screen-loader を起動スクリプトと CSS が拾う。
// プレミアムだけ黒×ゴールドの高級仕様にする（本体 #1088）。スタンダードのクラスは変えない。大きさ・角丸・余白・太さ・タップ時の縮みは共通。
const premiumCtaClass = "flex min-h-11 flex-1 items-center justify-center rounded-md border border-[#C9A227] bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 py-2 text-sm font-semibold text-pure-white shadow-[inset_0_1px_0_rgba(255,215,120,0.45),0_2px_8px_rgba(0,0,0,0.35)] transition active:scale-[0.98]";
const standardCtaClass = "flex min-h-11 flex-1 items-center justify-center rounded-md bg-[#EF442D] px-3 py-2 text-sm font-semibold text-pure-white transition active:scale-[0.98]";

function FeaturedCtaLink({ href, premium, children }: { href: string; premium: boolean; children: ReactNode }) {
  const id = useId();
  return (
    <Link href={href} data-pending-link="" data-screen-loader="" onNavigate={() => markLinkPending(id, href)} className={premium ? premiumCtaClass : standardCtaClass}>
      {children}
    </Link>
  );
}

// 価格は名称（スタンダード／プレミアム）の一段下に出す。横並びだと金額の途中（16,／000円）で
// 折り返して崩れるため（2026-12-23 運営者指示）。価格側は nowrap で1行に保つ。
// 全体の文字列（textContent）は従来どおり「名称 価格」のままにする。
const ctaLabelClass = "flex flex-col items-center leading-tight";

// プレミアムのラベルを最初のスペースで「名称」と「価格」に分け、名称を金、価格を白で描く（本体 #1088）。
function PremiumCtaLabel({ label }: { label: string }) {
  const at = label.indexOf(" ");
  if (at < 0) return <span className={ctaLabelClass}><span className="whitespace-nowrap tracking-[0.06em] text-[#E8C766]">{label}</span></span>;
  return (
    <span className={ctaLabelClass}>
      <span className="whitespace-nowrap tracking-[0.06em] text-[#E8C766]">{label.slice(0, at)}</span>
      {" "}
      <span className="whitespace-nowrap [word-break:keep-all] text-pure-white">{label.slice(at + 1)}</span>
    </span>
  );
}

// スタンダードも名称と価格を分け、価格は一段下に折り返さず出す。
function StandardCtaLabel({ label }: { label: string }) {
  const at = label.indexOf(" ");
  if (at < 0) return <span className={ctaLabelClass}><span className="whitespace-nowrap">{label}</span></span>;
  return (
    <span className={ctaLabelClass}>
      <span className="whitespace-nowrap">{label.slice(0, at)}</span>
      {" "}
      <span className="whitespace-nowrap [word-break:keep-all]">{label.slice(at + 1)}</span>
    </span>
  );
}

function FeaturedContent({ result, country, priceCountry, children }: { result: Loaded; country: "JP" | "US"; priceCountry: "JP" | "US"; children?: ReactNode }) {
  // 表示中のコーチ。初期表示は回した並びの先頭（本体 #1169。前回の表示は保存・復元しない）。
  // ただし申込みフォームから戻ったとき（?coach=指定）は、そのコーチから始める（本体 #2282。
  // ログインを挟むと履歴が切れてカルーセル先頭に戻り、選び直しになっていた）。
  const [index, setIndex] = useState(() => {
    if (typeof window === "undefined" || "error" in result) return 0;
    const requested = new URLSearchParams(window.location.search).get("coach")?.trim() ?? "";
    const at = result.coaches.findIndex((coach) => coach.id === requested);
    return at > 0 ? at : 0;
  });
  // 取得失敗・0人でも FAQ（children）は表示する（#1825）。
  if ("error" in result) return (<><p role="alert" className="text-sm text-red-400">{L("読み込みに失敗しました")}</p>{children}</>);
  const coaches = result.coaches;
  if (!coaches.length) return (<><p className="text-sm text-slate-200">{L("このコーチは現在公開されていません。")}</p>{children}</>);
  const current = Math.min(index, coaches.length - 1);
  const coach = coaches[current];

  // ドルで見せるか。米国居住は従来どおり常にドル。未ログインの英語表示（priceCountry が US）は、
  // API の米国見積もりがあるコーチだけドルにし、無いコーチ（旧 API・見積もり不可）は従来の円表示に倒す。
  const usdLabels = country === "US" || (priceCountry === "US" && formatUSDisplayPrice(coach.prices?.standard?.US) !== null);
  const quoteCountry = usdLabels ? "US" : "JP";
  const standardQuote = coach.prices?.standard?.[quoteCountry];
  const premiumQuote = coach.prices?.premium?.[quoteCountry];
  const usStandardPrice = formatUSDisplayPrice(standardQuote);
  const usPremiumPrice = formatUSDisplayPrice(premiumQuote);

  // 国内の円表示には（税込）を付ける。旧 API の円表示と揃える（穴調査 13-8、本体 #2059）。
  const jpQuoteLabel = (plan: "standard" | "premium") => {
    const label = formatQuote(coach.prices!, plan);
    return coach.prices?.[plan]?.JP?.available ? L("{price}（税込）", { price: label }) : label;
  };
  // 国内の CTA は旧 API の円表示にも対応する。米国価格は API のドル見積もりを使う。
  const standardLabel = usdLabels
    ? `${L("スタンダード")} ${usStandardPrice ?? L("価格未確定・販売不可")}`
    : coach.prices ? `${L("スタンダード")} ${jpQuoteLabel("standard")}` : typeof coach.review_price_yen === "number"
      ? L("スタンダード ¥{v0}（税込）", { v0: displayPriceAmount(coach.review_price_yen) })
      : L("スタンダード");
  const premiumLabel = usdLabels
    ? (usPremiumPrice ? `${L("プレミアム")} ${usPremiumPrice}` : null)
    : coach.prices ? (premiumQuote?.available ? `${L("プレミアム")} ${jpQuoteLabel("premium")}` : null) : typeof coach.premium_price_yen === "number"
      ? L("プレミアム ¥{v0}（税込）", { v0: displayPriceAmount(coach.premium_price_yen) })
      : null;
  const ctas = [
    { label: standardLabel, href: `/coaching/new?coach=${encodeURIComponent(coach.id)}&pay=card`, premium: false },
    ...(premiumLabel ? [{ label: premiumLabel, href: premiumRequestHref(coach.id), premium: true }] : []),
  ];
  const open = coach.on_duty;
  // A15: 容量満杯は単発だけ止め、プレミアムは待ち案内付きで購入可能 (coachonboarding.Display)。
  const capacityFull = coach.capacity_full === true;
  // 申込みできるかは申込みの国（country）で決める。表示通貨（usdLabels）では変えない。
  const standardAvailable = coach.standard_available !== false && (country === "JP" || usStandardPrice !== null);
  const rateNotice = formatQuoteNotice(standardQuote) ?? formatQuoteNotice(premiumQuote);

  return (
    <>
      {coaches.length === 1 ? (
        <>
          <CoachPanel coach={coach} headingID="featured-about" />
          {children}
        </>
      ) : (
        <CoachSlides coaches={coaches} current={current} onChange={setIndex}>{children}</CoachSlides>
      )}

      <div data-testid="featured-cta" data-bottom-action-bar="" className="glass fixed inset-x-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-20 border-t border-white/20 bg-white/10 p-3 md:bottom-0 md:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
        <div className="mx-auto flex max-w-md flex-col gap-2">
          {open ? null : <p className="text-center text-xs font-semibold text-red-400">{L("現在は受付を停止しています")}</p>}
          {/* 満杯でもプレミアムは押せるので、待ちが出ることを添える（穴調査 13-4） */}
          {open && capacityFull ? <p className="text-center text-xs font-semibold text-amber-300">{premiumLabel ? L("スタンダードは満杯です。プレミアムは開始まで待つ場合があります") : L("現在は満杯です")}</p> : null}
          {rateNotice ? <p className="text-center text-xs text-slate-300">{rateNotice}</p> : null}
          <div className="flex gap-2">
            {ctas.map((item) => open && (item.premium || (standardAvailable && !capacityFull)) ? (
              <FeaturedCtaLink key={item.href} href={item.href} premium={item.premium}>
                {item.premium ? <PremiumCtaLabel label={item.label} /> : <StandardCtaLabel label={item.label} />}
              </FeaturedCtaLink>
            ) : (
              // 停止中のプレミアムは黒系の背景と薄い金の枠でスタンダードと区別する。文字は灰色のまま色分けしない（本体 #1088）。
              <span key={item.href} aria-disabled="true" className={item.premium
                ? "flex min-h-11 flex-1 cursor-not-allowed items-center justify-center rounded-md border border-[#C9A227]/40 bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 py-2 text-sm font-semibold text-slate-400"
                : "flex min-h-11 flex-1 cursor-not-allowed items-center justify-center rounded-md bg-white/10 px-3 py-2 text-sm font-semibold text-slate-400"}>
                {/* 停止中は色分けせず、名称の下に価格を折り返さず出す。 */}
                <StandardCtaLabel label={item.label} />
              </span>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

function CoachPanel({ coach, headingID, active = true }: { coach: PublicCoach; headingID: string; active?: boolean }) {
  return (
    <>
      <CoachProfile active={active} coach={coach} headingID={headingID} />
      <FeaturedSteps />
      <FeaturedOfferItems showPremium={typeof coach.premium_price_yen === "number"} />
    </>
  );
}

// 流れ（1・2・3ステップ、本体 #1247）。各スライドのプロフィールと得られるものの間に1組ずつ置く。
// スタンダード／プレミアムに分けず、文言はコーチ・プラン・受付状態によらず共通。見た目は #1222 で削除する前の節と同じ。
// 可視の見出しは付けず、section のラベルだけ「添削の流れ」にする。
// 日本語は文節ごとに inline-block で区切り、狭い枠でも「送／る」「回／答」のように語の途中で折れないようにする（12/22 iPhone 幅点検）。
// 英語は語の区切りで折れるので、辞書の訳をそのまま出す。
// label は L() を通した文言。日本語のときだけ breakAt 文字目で2つの文節に分ける。
function featuredStepLabel(label: string, breakAt: number): ReactNode {
  if (currentLocale() === "en" && englishLoaded()) return label;
  return [label.slice(0, breakAt), label.slice(breakAt)].map((p, i) => <span key={i} className="inline-block">{p}</span>);
}
function FeaturedSteps() {
  const steps = [
    featuredStepLabel(L("動画と質問を送る"), 6),
    featuredStepLabel(L("コーチに届く"), 4),
    featuredStepLabel(L("48時間以内に回答"), 7),
  ];
  return (
    <section aria-label={L("添削の流れ")} className="space-y-2">
      <ol data-testid="featured-steps" className="grid grid-cols-3 gap-2 text-center text-xs">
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

// このコーチの診断で得られるもの（本体 #1204、見出しは #1247）。各スライドの流れの後に、そのコーチ用の節を1組ずつ置く。
// タイトルだけをプラン別に出す（説明文・価格は書かない）。スタンダードのチップの見た目はコーチ詳細の CoachOfferItems に揃える。
// スタンダード：固定4項目だけ。コーチの追加項目は特集ページには出さない（2026-12-05 運営者指示）。
// プレミアム：動画5本まで・動画ごとのコメントを3タイトルで表示する（#1224、#2285）。合計1〜5本なので「まで」を付ける（穴調査 13-10、本体 #2059）。
// プレミアムのチップは固定 CTA のプレミアムボタン（本体 #1088）と同じ黒×金にして、スタンダードより濃く見せる（2026-12-05 運営者指示）。
// プレミアムの部分（小見出し＋3チップ）は、プレミアムを設定している（premium_price_yen が number の）コーチだけに出す。
// 判定は固定 CTA のプレミアムボタンと同じで、null・フィールドなし（古い API）では DOM に出さない。受付停止中かどうかは条件に入れない（本体 #1242）。
// 見本動画は出さない。
const standardOfferChipClass = "max-w-full break-words rounded-lg border border-white/30 bg-white/5 px-3 py-1.5 text-slate-100";
const premiumOfferChipClass = "max-w-full break-words rounded-lg border border-[#C9A227] bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)] px-3 py-1.5 font-semibold tracking-[0.04em] text-[#E8C766] shadow-[inset_0_1px_0_rgba(255,215,120,0.45),0_2px_8px_rgba(0,0,0,0.35)]";
function FeaturedOfferItems({ showPremium }: { showPremium: boolean }) {
  const id = useId();
  const plans = [
    { key: "standard", heading: L("スタンダード"), titles: fixedOfferTitles(), chipClass: standardOfferChipClass },
    ...(showPremium ? [{
      key: "premium",
      heading: L("プレミアム"),
      titles: [
        L("動画5本まで見てもらえる"),
        L("動画ごとにコメント"),
        L("動画ごとに注釈写真2枚まで"),
      ],
      chipClass: premiumOfferChipClass,
    }] : []),
  ];
  return (
    <section data-testid="featured-offer-items" aria-labelledby={id} className="space-y-3 text-sm">
      <h2 id={id} className="text-sm font-bold text-slate-100">{L("このコーチの診断で得られるもの")}</h2>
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

// プロフィール。流れ・得られるものと一緒にスライドする。
// 上はコーチ詳細のヘッダーと同じ形（本体 #1238）：左に写真、右列に国旗＋名前（h2）・種目チップ（種目ごとに1つ）・本人確認ピル。
// 下は全幅で 記録（Trophy＋太字、#1404） → 成績や指導経験 → SNS → 写真列（#1413） → ひとこと。担当サービスは特集には出さない。
// 下段の記録・成績・ひとことは中央の塊に寄せる（本体 #1248）。SNS 行と写真列は左詰め（本体 #1413）。成績は縦線を揃えるため行は左揃えのまま、ブロックごと中央へ置く。
// 名前行は詳細と同じく国旗＋名前だけ（「コーチについて」は付けない、名前が無いときは「名前なし」、2026-12-05 運営者決定）。
// ページの h1 は見出し文。コーチの名前行は h2 のまま section のラベルにする。
// 実績の行頭・行末の絵文字（メダルなど）だけが折り返して単独行にならないよう、隣の語と一緒に改行しない塊にする。
function AchievementLine({ line }: { line: string }) {
  const head = line.match(/^(\p{Extended_Pictographic}\uFE0F?\s*\S+)(\s+.*)?$/u);
  if (head) {
    return (
      <>
        <span className="whitespace-nowrap">{head[1]}</span>
        {head[2] ?? ""}
      </>
    );
  }
  const tail = line.match(/^(.*\s)(\S+\s*\p{Extended_Pictographic}\uFE0F?)$/u);
  if (tail) {
    return (
      <>
        {tail[1]}
        <span className="whitespace-nowrap">{tail[2]}</span>
      </>
    );
  }
  return <>{line}</>;
}

// PB 行（本体 #1404 補足1、#2323・#2324）。Trophy＋記録全文を、利用可能幅の中で1行に収める。
// 記録の 18px での幅を実際のフォントで実測し、fitCoachRecordLine で文字・アイコン・間隔の大きさを決める。
// 収まる記録は従来どおり 18px（text-lg）のまま。11px でも収まらない極端な記録だけ省略せずに折り返す。
// 計測は描画前（useLayoutEffect）に行うので、2行→1行の跳ねやはみ出しは画面に出ない。
// 幅の変化（画面幅・回転・スライドの大きさ）・記録の変化・フォント読み込み完了で計り直し、広くなれば 18px に戻す。
// 文字列は1つの span にそのまま入れ、分割や複製はしない（読み上げは全文1回、アイコンは装飾）。
function CoachRecordLine({ record, active }: { record: string; active: boolean }) {
  const lineRef = useRef<HTMLParagraphElement>(null);
  const textRef = useRef<HTMLSpanElement>(null);
  const [fit, setFit] = useState<CoachRecordLineFit>({ ...coachRecordLineBase, wrap: false });

  useLayoutEffect(() => {
    const line = lineRef.current;
    const text = textRef.current;
    const container = line?.parentElement;
    if (!line || !text || !container) return;
    const measure = () => {
      const style = getComputedStyle(container);
      // text-lg、size-5、gap-2 は rem 指定。文字拡大時も同じ倍率で計測・描画する。
      const scale = (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16) / 16;
      const available = (container.clientWidth - (parseFloat(style.paddingLeft) || 0) - (parseFloat(style.paddingRight) || 0)) / scale;
      // 18px・折り返しなし・縮まない状態に一時的にして記録の幅を計る（描画前に戻すので画面には出ない）。
      const saved = { fontSize: text.style.fontSize, whiteSpace: text.style.whiteSpace, flexShrink: text.style.flexShrink, letterSpacing: text.style.letterSpacing };
      text.style.fontSize = `${coachRecordLineBase.fontSize * scale}px`;
      text.style.whiteSpace = "nowrap";
      text.style.flexShrink = "0";
      text.style.letterSpacing = "normal";
      const width = () => text.getBoundingClientRect().width / scale;
      const next = fitCoachRecordLine(width(), available);
      // 320px の4種目では下限でも足りない場合がある。字間を詰めた実幅と比較し、
      // 収まる分だけ詰める。限界を超える場合は通常の字間で全文を折り返す。
      if (next.wrap && available > 0) {
        text.style.fontSize = `${next.fontSize * scale}px`;
        const room = available - next.iconSize - next.gap;
        const natural = width();
        const limit = -0.065;
        text.style.letterSpacing = `${limit}em`;
        const compact = width();
        if (natural <= room) {
          next.wrap = false;
        } else if (compact <= room) {
          const spacing = limit * Math.min(1, (natural - room + 1) / (natural - compact));
          text.style.letterSpacing = `${spacing}em`;
          next.letterSpacing = width() <= room ? spacing : limit;
          next.wrap = false;
        }
      }
      Object.assign(text.style, saved);
      setFit((prev) => (prev.fontSize === next.fontSize && prev.iconSize === next.iconSize && prev.gap === next.gap && prev.letterSpacing === next.letterSpacing && prev.wrap === next.wrap ? prev : next));
    };
    measure();
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(() => measure());
      observer.observe(container);
    }
    let alive = true;
    const fonts = typeof document !== "undefined" ? document.fonts : undefined;
    const onFonts = () => { if (alive) measure(); };
    fonts?.ready?.then(onFonts, () => {});
    fonts?.addEventListener?.("loadingdone", onFonts);
    return () => {
      alive = false;
      observer?.disconnect();
      fonts?.removeEventListener?.("loadingdone", onFonts);
    };
  }, [record, active]);

  const shrunk = fit.fontSize !== coachRecordLineBase.fontSize;
  const iconShrunk = fit.iconSize !== coachRecordLineBase.iconSize;
  return (
    <p
      ref={lineRef}
      data-testid="coach-record"
      data-fit-font-size={fit.fontSize}
      data-fit-wrap={fit.wrap ? "true" : "false"}
      className="mx-auto flex w-fit max-w-full items-center justify-center gap-2 text-center text-lg font-bold text-white"
      // 小さくしたときも行の高さは 18px のときと同じ 28px に保ち、スライドの高さを跳ねさせない。
      style={shrunk || iconShrunk ? { fontSize: `${fit.fontSize / 16}rem`, lineHeight: "1.75rem", columnGap: `${fit.gap / 16}rem` } : undefined}
    >
      <Trophy className="size-5 shrink-0 text-amber-400" aria-hidden style={iconShrunk ? { width: `${fit.iconSize / 16}rem`, height: `${fit.iconSize / 16}rem` } : undefined} />
      <span ref={textRef} style={fit.letterSpacing ? { letterSpacing: `${fit.letterSpacing}em` } : undefined} className={`min-w-0 break-words ${fit.wrap ? "" : "whitespace-nowrap"}`.trim()}>{record}</span>
    </p>
  );
}

function CoachProfile({ coach, headingID, active }: { coach: PublicCoach; headingID: string; active: boolean }) {
  const name = coachDisplayText(coach.name, coach.name_en);
  const kana = coachKanaReading(coach.name_kana);
  const flag = countryFlagEmoji(coach.country_code);
  const record = coachRecordPillText(coach)?.trim() ?? "";
  const achievements = (coachDisplayFieldText(coach.achievements, coach.achievements_en) ?? "").split("\n").map((line) => line.trim()).filter(Boolean);
  const hitokoto = coachDisplayFieldText(coach.hitokoto, coach.hitokoto_en);
  const identityText = coachIdentityVerifiedText(coach.identity_verifier);

  return (
    <section aria-labelledby={headingID} className="space-y-3 text-sm">
      <div data-testid="featured-profile-header" className="flex items-start gap-4">
        <CoachAvatar url={coach.photo_url} name={name} size={112} />
        <div data-testid="featured-profile-side" className="min-w-0 flex-1 space-y-1.5 break-words">
          {/* 名前の読み（本体 #1386、設定は運営のみ #1888）。日本語表示で読みが設定されたコーチだけ。読みの中心は国旗を除いた名前の中心（本体 #1404）。長い名前（13文字以上）は1行に収まるよう文字を小さくする（本体 #1588）。 */}
          <CoachNameWithKana as="h2" nameProps={{ id: headingID }} nameClassName={`${(name || L("名前なし")).length >= 13 ? "text-xl" : "text-2xl"} font-bold`} flag={flag} name={name || L("名前なし")} kana={kana} gapClassName="gap-y-1.5" />
          {coach.events?.length ? <ul className="flex flex-wrap gap-1.5" aria-label={L("担当種目")}>
            {/* 種目が多いとき（4個以上）はチップの文字と余白を小さくして行数を抑える（本体 #1589）。 */}
            {coach.events.map((event) => <li key={event} className={`rounded-full border border-blue-400/40 bg-blue-500/15 py-0.5 font-semibold text-blue-200 ${coach.events.length >= 4 ? "px-2 text-[11px]" : "px-2.5 text-xs"}`}>{coachEventLabels[event]}</li>)}
          </ul> : null}
          {/* 本人確認の担い手（本体 #1155）。種目チップと同じピル枠で出す（#1199）。確認できているコーチ・表示フラグがオンのときだけ。 */}
          {identityText ? <p data-testid="coach-identity-verified" className="max-w-full break-words text-center rounded-full border border-emerald-400/40 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-semibold text-emerald-300">{identityText}</p> : null}
        </div>
      </div>
      {/* 記録（または「現役コーチ」）は枠なしの Trophy＋太字で、全文を分けずに中央寄せで出す（本体 #1404 補足1、詳細の記録と同じ形）。 */}
      {record ? (
        <CoachRecordLine active={active} record={record} />
      ) : null}
      {achievements.length ? (
        <ul className="mx-auto w-fit max-w-full space-y-1.5" aria-label={L("成績や指導経験")}>
          {achievements.map((line, index) => <li key={index} className="border-l-2 border-blue-400/60 pl-2 break-words text-slate-100"><AchievementLine line={line} /></li>)}
        </ul>
      ) : null}
      {/* SNS 行は左詰め（本体 #1413）。先頭に運営が設定した証拠リンク（「公式記録」ピル）を出す。
          証拠リンクだけのコーチ（sns_urls が空）でも行を出す。 */}
      {(coach.sns_urls ?? []).length || coach.proof_url ? (
        <div data-testid="coach-sns-row" className="flex flex-wrap justify-start gap-1.5">
          {coach.proof_url ? <CoachProofEntry href={coach.proof_url} /> : null}
          {(coach.sns_urls ?? []).map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
        </div>
      ) : null}
      {/* SNS 行の直下の写真列（本体 #1413）：コーチが選んだ写真（最大4枚）のみ。証拠画像は出さない（本体 #1576）。写真が無ければ出さない。 */}
      <CoachPhotoStrip name={name || L("コーチ")} photoUrls={coach.profile_photo_urls} />
      {hitokoto ? <p className="whitespace-pre-wrap break-words text-center text-slate-100">{hitokoto}</p> : null}
    </section>
  );
}

// 2人以上のときの横スライド。プロフィール・流れ・得られるもの・よくある質問（children）を1枚のパネルとし、
// 横スワイプ（スクロールスナップ）やドット・矢印で切り替える。横スクローラはこれ1つだけ（#1825）。
// ドットはスライドの上（写真の上）に置く（運営者指示 2026-11-26）。
// 横に動くのはこの領域の中だけ（ページ全体は横スクロールしない）。表示していないスライドは読み上げ・フォーカスの対象から外す。
// 表示中のスライドのドットだけを幅28pxの横長にする（本体 #1277）。
// 前へ／次へボタン。コーチ一覧の種目チップ列の矢印（#676）と同じ見た目で、PC幅だけに出す。
const slideArrowClass =
  "hidden shrink-0 items-center justify-center rounded-full border border-white/20 bg-white/10 p-1.5 text-slate-300 hover:bg-white/16 hover:text-white disabled:opacity-30 disabled:hover:bg-white/10 disabled:hover:text-slate-300 md:inline-flex";

// スライド領域の高さ（本体 #1406）。横一列の flex スクローラは、そのままだと最も高いスライドの高さになり、
// 短いコーチを表示するとプロフィールの下（ステップ節との間）に高さの差分だけ空白が残る。
// そこで領域の高さを、スクロール位置で見えているスライドの実測の高さに合わせる。
// - 位置は scrollLeft / clientWidth（先頭〜最後のスライドの範囲にクランプ）。表示中 index ではなく位置から決めるので、
//   index の一時的な巻き戻り（本体 #1405）の影響を受けない。
// - スナップした位置（誤差 1px 以内）では、そのスライドの高さ。スワイプ途中など2枚にまたがるときは、見えている2枚のうち高い方にして、
//   入りかけのスライドの下部を切り取らない。
// - まだ測れていないスライドがあるときは null（高さを指定せず、従来どおり最も高いスライドの高さ）。
// 各スライドの高さは ResizeObserver で測って保持し、スクロール中は保持した値と位置だけから計算する（スクロールのたびに DOM を実測しない）。
export function slideViewportHeight(heights: readonly (number | undefined)[], count: number, scrollLeft: number, clientWidth: number): number | null {
  if (count < 1 || !(clientWidth > 0)) return null;
  const pos = Math.min(count - 1, Math.max(0, scrollLeft / clientWidth));
  const nearest = Math.round(pos);
  const indexes = Math.abs(pos - nearest) * clientWidth <= 1 ? [nearest] : [Math.floor(pos), Math.ceil(pos)];
  const values = indexes.map((i) => heights[i]);
  if (values.some((value) => typeof value !== "number" || !(value > 0))) return null;
  return Math.max(...(values as number[]));
}

function applySlideViewportHeight(el: HTMLDivElement, heights: readonly (number | undefined)[], count: number) {
  const height = slideViewportHeight(heights, count, el.scrollLeft, el.clientWidth);
  const next = height === null ? "" : `${height}px`;
  if (el.style.height !== next) el.style.height = next;
}

// スライドの左右の透明の余白（本体 #1488、#2551 で 2px から 16px へ拡大）。スライドは隙間なく横に並ぶので、内容が縁に接していると
// （幅いっぱいの実績リストの左の罫線、流れの枠など）、静止位置のわずかなずれで隣のスライドの縁がスライド領域の端に覗く。
// 各スライドの左右に 16px の余白を置き、領域を同じだけ外へ広げるので、内容の位置と幅は変わらない
// （親 main の px-4 の範囲内なので、ページ全体の横スクロールは発生しない）。
// 隣の内容は領域の端から 16px 以上離れるため、スワイプが途中位置で止まっても文字の断片だけが端に浮かない。
// スライドの幅は領域の幅のまま（w-full）なので、位置の算出（scrollLeft / clientWidth）と高さ調整（本体 #1406）はそのまま使える。
// また、ごく狭い表示幅で内容（長い名前など）がスライドの幅を超えても隣のスライドの側に描かれないよう、横だけ切り取る（縦は切り取らない）。
export const slideGutterClass = "px-4 overflow-x-clip";
export const slideScrollerGutterClass = "-mx-4";

// 矢印・ドット起点のスムーズスクロールが静まったとみなすまでの間隔（ミリ秒）。スクロール中は毎フレーム scroll が来るので、これだけ途切れたら止まったとみなす。
const slideSettleMs = 150;

function CoachSlides({ coaches, current, onChange, children }: { coaches: PublicCoach[]; current: number; onChange: (index: number) => void; children?: ReactNode }) {
  const scroller = useRef<HTMLDivElement>(null);
  const slideEls = useRef<(HTMLDivElement | null)[]>([]);
  const slideHeights = useRef<(number | undefined)[]>([]);
  const baseID = useId();
  // 矢印・ドットで始めたスクロールの目標（本体 #1405）。目標がある間は表示中のコーチを目標に固定し、
  // スクロール途中の位置で前のコーチへ巻き戻さない（クリック起点と位置起点の2系統が競合して 新→旧→新 と往復していた）。
  const target = useRef<number | null>(null);
  const moved = useRef(false);
  // 最後に処理した scroll の位置（本体 #2419）。静まったかの判定で、この位置から実際に動いていないかを確かめる。
  const lastLeft = useRef(0);
  // ?coach=指定で途中から始める場合（本体 #2282）は、描画前にそのスライドの位置へ合わせる。
  const initialCurrent = useRef(current);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && initialCurrent.current > 0 && el.clientWidth) {
      el.scrollLeft = initialCurrent.current * el.clientWidth;
    }
    // 初回だけ。後の移動は show() とスワイプが担う。
  }, []);
  const settleTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // スワイプの途中位置で止まったままにならないための補正（本体 #2551）。指で押さえている間は補正しない。
  const touching = useRef(false);
  const snapTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // FAQ 複製の details 開閉状態（#1825）。1枚で開閉したら他スライドの同じ質問も揃える。
  const faqOpenStates = useRef<boolean[]>([]);

  // FAQ 見出し id の一意化と details 開閉の引き継ぎ。children はサーバーコンポーネントのため
  // cloneElement で prop を差し替えても効かず、描画前に DOM を書き換える。
  // 1枚目は coaching-faq、2枚目以降は coaching-faq-2…とし、section の aria-labelledby を対応させる。
  useLayoutEffect(() => {
    slideEls.current.slice(0, coaches.length).forEach((slide, i) => {
      const section = slide?.querySelector<HTMLElement>("[data-coaching-faq]");
      if (!section) return;
      const headingId = i === 0 ? "coaching-faq" : `coaching-faq-${i + 1}`;
      const heading = section.querySelector("h2");
      if (heading && heading.id !== headingId) heading.id = headingId;
      if (section.getAttribute("aria-labelledby") !== headingId) section.setAttribute("aria-labelledby", headingId);
      section.querySelectorAll("details").forEach((details, j) => {
        const open = faqOpenStates.current[j] ?? false;
        if (details.open !== open) details.open = open;
      });
    });
  });

  // details の開閉を全スライドの FAQ 複製で同期する。プログラム設定で発火する toggle は
  // 同値チェックで止まるため無限ループしない。toggle はバブルしない環境があるため
  // スクローラでキャプチャして捕捉する。
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const onToggleCapture = (event: Event) => {
      const details = event.target as HTMLElement;
      if (details.tagName !== "DETAILS") return;
      const section = details.closest("[data-coaching-faq]");
      if (!section || !el.contains(section)) return;
      const index = [...section.querySelectorAll("details")].indexOf(details as HTMLDetailsElement);
      if (index < 0) return;
      const open = (details as HTMLDetailsElement).open;
      faqOpenStates.current[index] = open;
      el.querySelectorAll("[data-coaching-faq]").forEach((other) => {
        const target = other.querySelectorAll("details")[index];
        if (target && target.open !== open) target.open = open;
      });
    };
    el.addEventListener("toggle", onToggleCapture, true);
    return () => el.removeEventListener("toggle", onToggleCapture, true);
  }, []);

  // 各スライドの高さを ResizeObserver で測る（本体 #1406）。内容の変化・画面幅の変更による折り返しにも追随する。
  // 描画前に1回だけ測って反映し、最も高いスライドの高さが一瞬見えないようにする。ResizeObserver が無い環境では何もしない（従来の高さ）。
  useLayoutEffect(() => {
    const el = scroller.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const count = coaches.length;
    const measure = (slide: Element) => {
      const i = slideEls.current.indexOf(slide as HTMLDivElement);
      if (i >= 0 && i < count) slideHeights.current[i] = (slide as HTMLElement).offsetHeight;
    };
    slideHeights.current = [];
    const targets = slideEls.current.slice(0, count).filter((slide): slide is HTMLDivElement => slide !== null);
    targets.forEach(measure);
    applySlideViewportHeight(el, slideHeights.current, count);
    const observer = new ResizeObserver((entries) => {
      entries.forEach((entry) => measure(entry.target));
      applySlideViewportHeight(el, slideHeights.current, count);
    });
    targets.forEach((slide) => observer.observe(slide));
    return () => {
      observer.disconnect();
      el.style.height = "";
    };
  }, [coaches]);

  useEffect(() => () => { clearTimeout(settleTimer.current); clearTimeout(snapTimer.current); }, []);

  // スクロール位置に最も近いスライド。
  function positionIndex(el: HTMLDivElement) {
    return Math.min(coaches.length - 1, Math.max(0, Math.round(el.scrollLeft / el.clientWidth)));
  }

  // 目標を外し、以後は位置から表示中のコーチを決める。
  function release() {
    target.current = null;
    clearTimeout(settleTimer.current);
  }

  // スクロールが静まったら目標を外す。実際に動いていたなら、止まった位置（スナップ先）のコーチに合わせる。
  // 途中でスワイプ等に上書きされて目標と違う位置で止まっても、表示が目標のまま固まらない。
  function scheduleSettle() {
    clearTimeout(settleTimer.current);
    settleTimer.current = setTimeout(() => {
      if (target.current === null) return;
      const el = scroller.current;
      // 本体 #2419：描き直しなどで主スレッドが塞がると、スムーズスクロール自体は進んでいても scroll の通知が
      // 150ms 以上届かないことがある。位置が最後に処理した scroll から動いていれば、まだスクロール中とみなして待ち続ける
      // （ここで目標を外すと、後から届く途中位置の scroll で間のコーチを一瞬表示してしまう）。
      if (el && Math.abs(el.scrollLeft - lastLeft.current) >= 1) {
        lastLeft.current = el.scrollLeft;
        moved.current = true;
        scheduleSettle();
        return;
      }
      release();
      // 閉じ込めた current は古いことがあるので比べずに渡す（同じ値なら描き直さない）。
      if (moved.current && el && el.clientWidth) onChange(positionIndex(el));
    }, slideSettleMs);
  }

  // スワイプが静まったら、スナップ位置からずれたまま止まっていないか確かめ、ずれていれば最も近い位置へ補正する（本体 #2551）。
  // iOS Safari では、スクロール中の高さ書き換えや再描画のタイミングで snap-mandatory の吸着が確定せず、
  // 途中位置で止まって隣のスライドの縁が見えたままになることがある。指で押さえている間は補正せず、離れてから判定する。
  function scheduleSnapCorrection() {
    clearTimeout(snapTimer.current);
    snapTimer.current = setTimeout(() => {
      if (touching.current || target.current !== null) return;
      const el = scroller.current;
      if (!el || !el.clientWidth) return;
      // 最後に処理した scroll から動いていれば、まだスクロール中とみなして待ち続ける（本体 #2419 と同じ判定）。
      if (Math.abs(el.scrollLeft - lastLeft.current) >= 1) {
        lastLeft.current = el.scrollLeft;
        scheduleSnapCorrection();
        return;
      }
      const nearest = positionIndex(el) * el.clientWidth;
      if (Math.abs(el.scrollLeft - nearest) > 1 && typeof el.scrollTo === "function") {
        el.scrollTo({ left: nearest, behavior: "smooth" });
      }
    }, slideSettleMs);
  }

  // スワイプでは、スクロール位置（隣との半分を過ぎたか）から表示中のコーチを決める。
  function handleScroll() {
    const el = scroller.current;
    if (!el || !el.clientWidth) return;
    // 高さはスクロール位置から決める（本体 #1406）。保持した実測値だけを使い、ここでは DOM を実測しない。
    // 矢印・ドットの目標（本体 #1405）の有無に関わらず、見えているスライドに合わせる。
    if (typeof ResizeObserver !== "undefined") applySlideViewportHeight(el, slideHeights.current, coaches.length);
    lastLeft.current = el.scrollLeft;
    if (target.current !== null) {
      moved.current = true;
      // 目標に着いたら確定。着くまでは途中の位置で表示を変えない。
      if (Math.abs(el.scrollLeft - target.current * el.clientWidth) < 1) {
        const reached = target.current;
        release();
        onChange(reached);
      } else {
        scheduleSettle();
      }
      return;
    }
    const next = positionIndex(el);
    if (next !== current) onChange(next);
    scheduleSnapCorrection();
  }

  function show(next: number) {
    onChange(next);
    const el = scroller.current;
    if (el && typeof el.scrollTo === "function") {
      target.current = next;
      moved.current = false;
      lastLeft.current = el.scrollLeft;
      scheduleSettle();
      el.scrollTo({ left: next * el.clientWidth, behavior: "smooth" });
    }
  }

  return (
    <div data-testid="featured-slides" className="space-y-3">
      <div className="flex items-center justify-center gap-2">
        <button
          type="button"
          onClick={() => show(current - 1)}
          disabled={current === 0}
          aria-label={L("前のコーチを表示")}
          className={slideArrowClass}
        >
          <ChevronLeft className="size-5" aria-hidden />
        </button>
        <div className="flex justify-center gap-2" data-testid="featured-dots">
          {coaches.map((coach, i) => (
            <button
              key={coach.id}
              type="button"
              onClick={() => show(i)}
              aria-label={L("{v0}人目のコーチを表示", { v0: i + 1 })}
              aria-current={i === current ? "true" : undefined}
              className={`flex h-6 ${i === current ? "w-11" : "w-6"} items-center justify-center transition-all duration-200 motion-reduce:transition-none`}
            >
              <span className={`block ${i === current ? "h-2 w-7" : "size-2"} rounded-full transition-all duration-200 motion-reduce:transition-none ${i === current ? "bg-[#1f9fff]" : "bg-slate-400/50"}`} />
            </button>
          ))}
        </div>
        <button
          type="button"
          onClick={() => show(current + 1)}
          disabled={current === coaches.length - 1}
          aria-label={L("次のコーチを表示")}
          className={slideArrowClass}
        >
          <ChevronRight className="size-5" aria-hidden />
        </button>
      </div>
      <div
        ref={scroller}
        onScroll={handleScroll}
        // スワイプ・ホイール・キー操作でスクロールを上書きしたら、矢印・ドットの目標を外して位置に従う。
        onTouchStart={() => { touching.current = true; release(); }}
        onTouchEnd={() => { touching.current = false; scheduleSnapCorrection(); }}
        onTouchCancel={() => { touching.current = false; scheduleSnapCorrection(); }}
        onPointerDown={release}
        onWheel={release}
        onKeyDown={release}
        aria-label={L("コーチのプロフィール")}
        role="region"
        // 高さを表示中のスライドに合わせたとき、より高い非表示スライドがはみ出したり縦スクロールバーが出たりしないよう、縦は切り取る（本体 #1406）。
        // 隣のスライドの縁が覗かないよう、スライドの左右に透明の余白（slideGutterClass）を置き、その分だけ領域を外へ広げる（本体 #1488）。
        className={`${slideScrollerGutterClass} flex snap-x snap-mandatory items-start overflow-x-auto overflow-y-hidden overscroll-x-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden`}
      >
        {coaches.map((coach, i) => (
          <div key={coach.id} ref={(node) => { slideEls.current[i] = node; }} data-testid="featured-slide" aria-hidden={i !== current} inert={i !== current} className={`${slideGutterClass} w-full shrink-0 snap-start snap-always space-y-6`}>
            <CoachPanel active={i === current} coach={coach} headingID={i === 0 ? "featured-about" : `${baseID}-about-${i}`} />
            {children}
          </div>
        ))}
      </div>
    </div>
  );
}
