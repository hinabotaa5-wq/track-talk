"use client";

import { CoachAvatar } from "@/components/coach-photo";
import { CoachInviteForm } from "@/components/coach-invite";
import { CountBadge } from "@/components/count-badge";
import { FormError } from "@/components/form-error";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachPhotoForm } from "@/components/coach-photo";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { premiumPriceUnset, type CoachPrices } from "@/lib/coach-price";
import { coachApplyPath } from "@/lib/coach-recruit";
import { coachingEnabled } from "@/lib/features";
import { isForeignCoach } from "@/lib/foreign-coach-consent";
import { formatEarningsYen } from "@/lib/format";
import { L, t, type Locale } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import type {
  CoachApplication,
  CoachEarnings,
  CoachRequests,
} from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import {
  BellRing,
  History,
  Inbox,
  JapaneseYen,
  MessageSquareText,
  PenLine,
  ShieldCheck,
  UserRound,
  Wallet,
} from "lucide-react";
import Link from "next/link";
import { MainTabLink } from "@/components/main-tab-link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useState, type CSSProperties, type ReactNode } from "react";

// コーチ画面。承認されたコーチの入口はタイルの1画面にし、中身はタイル先の個別画面で扱う。
// 返答は /coach/requests/{id} で書く。パーソナル指導の申し込みへの返事と、プランの作成は個別画面でする。

function Tile({
  href,
  label,
  Icon,
  badge,
  badgeKind = "count",
  dot,
  locale,
}: {
  href: string;
  label: string;
  Icon: typeof Inbox;
  badge?: number;
  // バッジの読み上げ。"count" は「（n件）」、"unread" は「（未読n件）」（感想タイル、本体 #2384）。
  badgeKind?: "count" | "unread";
  // 要対応の点。true は従来のオレンジ（口座）、"red" は赤丸（プレミアム価格の未設定、本体 #1233）。どちらも数字は付けない。
  dot?: boolean | "red";
  locale: Locale;
}) {
  const count = badge ?? 0;
  const ariaLabel = count > 0 ? t(locale, badgeKind === "unread" ? "coach.tile.unread" : "coach.tile.count", { label, count }) : dot ? t(locale, "coach.tile.attention", { label }) : label;
  // タイル先は全てログイン必須の動的画面で、通常の先読みでは中身が用意されず、タップ後に
  // サーバー往復が始まるまで無反応に見えていた（#2102）。全体を先読みし、タップした瞬間に
  // 読み込み表示（ScreenLoader とタイルの色）が出る入口にする。先読みはコーチ本人の画面だけ。
  return (
    <MainTabLink
      prefetch={true}
      eagerPrefetch
      href={href}
      aria-label={ariaLabel}
      className="relative flex aspect-square flex-col items-center justify-center gap-1 rounded-xl border border-white/20 bg-white/10 px-1 py-3 text-center transition active:scale-[0.98]"
    >
      <Icon className="size-6" aria-hidden />
      <span className="coach-tile-label max-w-full text-center text-[11px] font-semibold leading-tight [overflow-wrap:break-word]">{label}</span>
      <CountBadge count={count} />
      {count === 0 && dot ? (
        <span aria-hidden className={`absolute -right-1 -top-1 size-3 rounded-full ${dot === "red" ? "bg-red-500" : "bg-amber-400"}`} />
      ) : null}
    </MainTabLink>
  );
}

// タイルの枠（本体 #580）。タイルは横幅駆動（repeat(3, 1fr)＋正方形）で、大きさは CSS が決める。
// JS は縦の余りだけ配分する：行ギャップを最大 +8px → 上下パディングを最大 28px → 残りは中央寄せ
// （align-content: center、globals.css の .coach-tiles）。タイルの大きさは期限アラート帯の有無で変えない
// （横幅駆動なので高さの影響を受けない）。高さ不足の画面では基準値のままにしてページ全体でスクロールする
// （タイルを縮めない）。basePadBlock は CSS の --coach-pad-block の既定とそろえる。
const basePadBlock = 12;
const maxPadBlock = 28;
const maxGapAdd = 8;
function CoachTiles({ label, children }: { label: string; children: ReactNode }) {
  const [vertical, setVertical] = useState<{ rowGap: number; padBlock: number } | null>(null);
  const ref = useCallback((el: HTMLDivElement | null) => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const compute = () => {
      const nav = el.firstElementChild;
      const tile = nav?.firstElementChild;
      if (!nav || !tile) return;
      const rowGapBase = Math.min(16, Math.max(12, window.innerWidth * 0.032));
      const tileSide = tile.getBoundingClientRect().width;
      if (!(tileSide > 0)) return;
      const rows = Math.ceil(nav.children.length / 3);
      const natural = tileSide * rows + rowGapBase * (rows - 1) + basePadBlock * 2;
      const leftover = el.clientHeight - natural;
      if (!(leftover > 0)) {
        setVertical((v) => (v === null ? v : null));
        return;
      }
      const gapAdd = rows > 1 ? Math.min(maxGapAdd, leftover / (rows - 1)) : 0;
      const padAdd = Math.min(maxPadBlock - basePadBlock, (leftover - gapAdd * (rows - 1)) / 2);
      const next = { rowGap: rowGapBase + gapAdd, padBlock: basePadBlock + padAdd };
      setVertical((v) =>
        v !== null && Math.abs(v.rowGap - next.rowGap) < 0.05 && Math.abs(v.padBlock - next.padBlock) < 0.05 ? v : next,
      );
    };
    const observer = new ResizeObserver(compute);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return (
    <div ref={ref} className="coach-tiles">
      <nav
        aria-label={label}
        className="grid gap-2"
        style={
          vertical
            ? ({ "--coach-row-gap": `${vertical.rowGap}px`, "--coach-pad-block": `${vertical.padBlock}px` } as CSSProperties)
            : undefined
        }
      >
        {children}
      </nav>
    </div>
  );
}

export function CoachDashboard() {
  const { session, token, loading } = useAuth();
  const locale = useLocale();
  const router = useRouter();
  const [coach, setCoach] = useState<CoachApplication | null | undefined>(undefined);
  // 価格の状態（価格タイルの赤丸に使う、本体 #1233）。取れないときは null のままで、赤丸を付けない。
  const [prices, setPrices] = useState<CoachPrices | null>(null);
  const [offers, setOffers] = useState<CoachRequests | null>(null);
  const [earnings, setEarnings] = useState<CoachEarnings | null>(null);
  // 未読の感想の件数（「感想」タイルの赤バッジ、本体 #2384）。取れないときは 0 のままでバッジを出さない。
  const [feedbackUnread, setFeedbackUnread] = useState(0);
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    async function loadDashboard() {
      try {
        // /v1/coach/me は非コーチにも 200 で application: null を返す。
        // 今までの添削の件数（completed_review_count）は履歴ページの上に移したので、ここでは使わない（本体 #1233）。
        const { application } = await apiFetch<{ application: CoachApplication | null }>("/v1/coach/me", { token });
        if (cancelled) return;
        setCoach(application);
        if (application?.status !== "approved") return;

        // コーチ本人だけが使う取得は、承認済みと確認してから開始する。
        // バッジの件数は、既存の一覧取得の再利用で賄う。取れなくても入口は出す。
        apiFetch<CoachRequests>("/v1/coach/requests", { token })
          .then((d) => {
            if (!cancelled) setOffers(d);
          })
          .catch(() => {});
        apiFetch<CoachEarnings>("/v1/coach/me/earnings", { token })
          .then((d) => {
            if (!cancelled) setEarnings(d);
          })
          .catch(() => {});
        apiFetch<CoachPrices>("/v1/coach/me/prices", { token })
          .then((d) => {
            if (!cancelled) setPrices(d);
          })
          .catch(() => {});
        // 未読の感想は、感想一覧を開いたときの既読化と同じ条件で数えた件数（本体 #2384）。
        // 一覧を開いて戻るとこの初期表示で読み直され、既読になった分は消える。
        apiFetch<{ coach_feedback_unread_count?: unknown }>("/v1/me/coaching/action-counts", { token })
          .then((d) => {
            const n = d?.coach_feedback_unread_count;
            if (!cancelled) setFeedbackUnread(typeof n === "number" && Number.isFinite(n) && n > 0 ? Math.floor(n) : 0);
          })
          .catch(() => {});
      } catch {
        if (!cancelled) setError(t(locale, "coach.loadError"));
      }
    }
    void loadDashboard();
    return () => {
      cancelled = true;
    };
  }, [token, locale]);

  async function save(next: { on_duty?: boolean; daily_cap?: number }) {
    if (!acquire()) return;
    setError("");
    try {
      const d = await apiFetch<{ application: CoachApplication }>("/v1/coach/me", {
        method: "PATCH",
        token,
        body: JSON.stringify(next),
      });
      setCoach(d.application);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.fields?.daily_cap || err.message : t(locale, "coach.saveError"));
    } finally {
      release();
    }
  }

  if (error && coach === undefined) return <FormError message={error} />;
  if (loading || !session || coach === undefined) return <PageLoading screen label={t(locale, "common.loading")} />;

  if (!coach || coach.status !== "approved") {
    return (
      <div className="mx-auto max-w-md space-y-4">
        <h1 className="text-2xl font-bold">{t(locale, "coach.title")}</h1>
        {/* コーチ登録は招待コードだけ（本体 #1202）。この画面そのものを招待コードの入力画面にする。
            suspended／ended はコードを使えない（#1188 の衝突規則と同じ）。 */}
        {coach?.status === "suspended" ? (
          <p className="text-sm leading-relaxed text-slate-200">{L("コーチの活動を停止しています。詳しくはお問い合わせください。")}</p>
        ) : coach?.status === "ended" ? (
          <p className="text-sm leading-relaxed text-slate-200">{L("コーチの登録は終了しました。残りの報酬は次の支払日にお支払いします。詳しくはお問い合わせください。")}</p>
        ) : (
          <>
            <p className="text-sm leading-relaxed text-slate-200">{t(locale, "coach.notReady")}</p>
            <CoachInviteForm token={token} onAccepted={setCoach} />
          </>
        )}
        {coach && (coach.status === "suspended" || coach.status === "ended" || coach.status === "withdrawn") ? (
          <Link href="/coach/payouts" className="block text-sm text-blue-300 underline">{t(locale, "coach.tile.payouts")}</Link>
        ) : null}
        {coach ? <Link href={coachApplyPath} className="block text-sm text-blue-300 underline">{t(locale, "coach.checkApplication")}</Link> : null}
      </div>
    );
  }

  if (!coachingEnabled) return (
    <div className="mx-auto max-w-md space-y-5">
      <h1 className="text-2xl font-bold">{t(locale, "coach.title")}</h1>
      <p className="text-sm leading-relaxed text-slate-200">{t(locale, "coach.preparing")}</p>
      <CoachPhotoForm application={coach} name={coach.name || null} token={token} onSaved={setCoach} />
      <Link href="/coach/about" className="block text-sm text-blue-300 underline">{t(locale, "coach.about")}</Link>
      <Link href="/coach/apply" className="block text-sm text-blue-300 underline">{t(locale, "coach.viewApplication")}</Link>
      {isForeignCoach(coach.country_code) ? <Link href="/coach/commerce" className="block text-sm text-blue-300 underline">{t(locale, "coach.tile.identity")}</Link> : null}
      <CoachWithdrawLink locale={locale} />
    </div>
  );

  const reviewingCount = offers?.reviewing.length ?? 0;
  const payoutsDot = !coach.payouts_ready;
  // プレミアム価格が未設定で、申請も切り替え待ちも無い（本人の手番）ときだけ、価格タイルに赤丸（本体 #1233）。
  // 特集ページではプレミアムのボタンが出ないので、本人に気づいてもらう。未対応件数（コーチボタンの数字）には数えない。
  const priceDot = premiumPriceUnset(prices) ? "red" : undefined;
  const [, payoutMonth, payoutDay] = earnings?.next_payout_date?.split("-") ?? [];

  // スマホでは、ランチャーをヘッダーと下部ナビの間の高さいっぱいに広げる（本体 #580）。
  // main を縦の flex にし（app/layout.tsx の coach-launcher）、タイルの枠が残りの高さを占める。
  // タイルは3列の正方形で横幅いっぱいに広げ、縦の余りは行ギャップ→上下パディング→中央寄せの順で吸収する
  // （CoachTiles と globals.css の .coach-tiles）。収まらない低い画面ではタイルを縮めず、ページ全体が縦にスクロールする。
  return (
    <div className="coach-launcher mx-auto flex w-full max-w-md flex-col gap-3 max-md:flex-1">
      <section aria-label={t(locale, "coach.status")} className="space-y-2 rounded-2xl border border-white/20 glass bg-white/10 p-3">
        <div className="flex items-center gap-3">
          <CoachAvatar url={coach.photo_url} name={coach.name || null} size={40} />
          <div className="min-w-0 flex-1">
            <p className="text-base font-bold leading-tight">{(coach.accepting ?? coach.on_duty) ? t(locale, "coach.onDuty") : t(locale, "coach.offDuty")}</p>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={coach.on_duty}
            aria-label={t(locale, "coach.onDuty")}
            disabled={pending}
            onClick={() => void save({ on_duty: !coach.on_duty })}
            className={`relative h-8 w-14 shrink-0 rounded-full transition disabled:opacity-50 ${coach.on_duty ? "bg-blue-600" : "bg-white/25"}`}
          >
            <span
              className={`absolute top-1 size-6 rounded-full bg-white transition-all ${coach.on_duty ? "left-7" : "left-1"}`}
            />
          </button>
        </div>
        {coach.on_duty && coach.accepting === false ? (
          <p className="text-xs text-amber-300">{t(locale, "coach.onDutyButNotAccepting")}</p>
        ) : null}
        <FormError message={error} />
        {error.includes("/coach/commerce") ? (
          <Link href="/coach/commerce" className="block text-sm text-blue-300 underline">{t(locale, "coach.tile.identity")}</Link>
        ) : null}
      </section>

      <CoachTiles label={t(locale, "coach.menu")}>
        <Tile locale={locale} href="/coach/reviewing" label={t(locale, "coach.tile.reviewing")} Icon={PenLine} badge={reviewingCount} />
        {/* 継続プランは休眠させたので（本体 #1007）、届いた相談・継続プランのタイルは出さない。
            追加相談・契約・申込みのタイルも出さない（本体 #1052）。各ルートは残す。
            身元情報のタイルは海外コーチにだけ出す（本体 #1593）。 */}
        {/* 価格の申請（本体 #1052）。 */}
        <Tile locale={locale} href="/coach/price" label={t(locale, "coach.tile.price")} Icon={JapaneseYen} dot={priceDot} />
        <Tile locale={locale} href="/coach/payouts" label={t(locale, "coach.tile.payouts")} Icon={Wallet} dot={payoutsDot} />
        <Tile locale={locale} href="/coach/profile" label={t(locale, "coach.tile.profile")} Icon={UserRound} />
        <Tile locale={locale} href="/me/push" label={t(locale, "coach.tile.push")} Icon={BellRing} />
        {/* 選手からの感想（本体 #911）。未読の感想の件数を赤バッジで出す（本体 #2384、運営者指示）。
            件数は感想が届いたときのコーチング通知の未読数で、旧匿名分の通知は表示開始後に作られるので、
            バッジだけ先に出て開いても見えない形にはならない。 */}
        <Tile locale={locale} href="/coach/feedback" label={t(locale, "coach.feedback")} Icon={MessageSquareText} badge={feedbackUnread} badgeKind="unread" />
        {/* 返却済みの添削を見返す履歴（本体 #1014）。件数は履歴ページの上に出すので、バッジは付けない（本体 #1233）。 */}
        <Tile locale={locale} href="/coach/history" label={t(locale, "coach.tile.history")} Icon={History} />
        {isForeignCoach(coach.country_code) ? (
          <Tile locale={locale} href="/coach/commerce" label={t(locale, "coach.tile.identity")} Icon={ShieldCheck} />
        ) : null}
      </CoachTiles>

      <footer className="space-y-1 border-t border-white/15 pt-3">
        {earnings ? (
          <p className="text-sm text-slate-200">
            {t(locale, "coach.unpaid")}{locale === "en" ? " " : ""}{formatEarningsYen(earnings.unpaid_yen, isForeignCoach(coach.country_code), coach.country_code)}
            {earnings.next_payout_date && earnings.next_payout_yen != null
              ? ` · ${t(locale, "coach.nextPayout", { month: Number(payoutMonth), day: Number(payoutDay) })} ${formatEarningsYen(earnings.next_payout_yen, isForeignCoach(coach.country_code), coach.country_code)}`
              : null}
          </p>
        ) : null}
        {earnings ? (
          <p className="text-xs text-slate-400">{L("回答を送った直後は、報酬が未払い額にまだ反映されていない場合があります。少し待ってから開き直してください。")}</p>
        ) : null}
        <CoachWithdrawLink bare locale={locale} />
      </footer>
    </div>
  );
}

// コーチだけをやめる入口。アカウントの退会（マイページ）とは別にする。
function CoachWithdrawLink({ bare = false, locale }: { bare?: boolean; locale: Locale }) {
  const link = (
    <Link href="/coach/withdraw" className="text-sm text-slate-300 underline">
      {t(locale, "coach.withdraw")}
    </Link>
  );
  if (bare) {
    return (
      <div className="space-y-1">
        {link}
        <p className="text-xs text-slate-400">{t(locale, "coach.withdrawNote")}</p>
      </div>
    );
  }
  return (
    <section className="space-y-1 border-t border-white/15 pt-4">
      {link}
      <p className="text-xs text-slate-400">{t(locale, "coach.withdrawNote")}</p>
    </section>
  );
}
