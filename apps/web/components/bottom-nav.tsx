"use client";
import { L } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";

import { MainTabLink } from "./main-tab-link";
import { useLayoutEffect, useSyncExternalStore } from "react";
import { readAccountOrigin } from "@/lib/account-origin";
import { mainTabLabel, t } from "@/lib/i18n";
import { lastTabChangedEvent, readLastTab } from "@/lib/last-tab";
import { isRegisterFlow } from "./register-flow";
import { usePathname } from "next/navigation";
import { createLucideIcon, GraduationCap, HeartPulse, Trophy, UserRound } from "lucide-react";
import { useGuardedLinkClick } from "./leave-guard";
import { useAuth } from "./auth-provider";
import { isInjuryBodyPart } from "@/lib/injury";
import { injuryEnabled } from "@/lib/features";

// メモのアイコン。lucide の NotebookPen から、左の4本線(ノートのリング)を外した形。
const MemoIcon = createLucideIcon("memo", [
  ["path", { d: "M13.4 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7.4", key: "body" }],
  [
    "path",
    {
      d: "M21.378 5.626a1 1 0 1 0-3.004-3.004l-5.01 5.012a2 2 0 0 0-.506.854l-.837 2.87a.5.5 0 0 0 .62.62l2.87-.837a2 2 0 0 0 .854-.506z",
      key: "pen",
    },
  ],
]);

export const mainTabs = [
  { id: "coaching", href: "/coaching", get label() { return L("コーチ"); }, icon: GraduationCap },
  { id: "memo", href: "/memo", get label() { return L("メモ"); }, icon: MemoIcon },
  { id: "competitions", href: "/competitions", get label() { return L("大会"); }, icon: Trophy },
  ...(injuryEnabled ? [{ id: "injury" as const, href: "/injury", get label() { return L("ケガ"); }, icon: HeartPulse }] : []),
] as const;

// mainTabs の label は日本語のまま（互換のため）。表示は mainTabLabel(id, locale) を使う（本体 #521）。

// マイページは下のメニューではなく、ヘッダー右上のアイコンから開く。
const meTab = { id: "me", href: "/me", get label() { return L("マイページ"); }, icon: UserRound } as const;

// フィードは当面閉じている（#1008）。"home" はタブに無いが、互換のため引数型に残し、該当タブが無いときの "/" を返す。
export function mainTabHref(id: (typeof mainTabs)[number]["id"] | "me" | "home", signedIn: boolean) {
  const tab = id === "me" ? meTab : mainTabs.find((item) => item.id === id);
  if (!tab) return "/";
  // ログインが要るのはマイページだけ。メモはログインなしでも見られ、書こうとしたときにログインへ案内する。
  if (id === "me" && !signedIn) return "/login";
  return tab.href;
}

export function activeMainTab(pathname: string) {
  if (pathname === "/" || pathname.startsWith("/reviews/")) return "home";
  if (["/coaching", "/coaches", "/coach", "/guardian", "/me/coaching", "/player"].some((base) => pathname === base || pathname.startsWith(`${base}/`))) return "coaching";
  // 紹介の説明ページはコーチングの仕組みなので、最後に開いたタブに関係なくコーチタブに固定する（#1028）。配下パスは無いので完全一致のみ。
  if (pathname === "/referral") return "coaching";
  if (pathname === "/competitions" || pathname.startsWith("/competitions/")) return "competitions";
  if (pathname.startsWith("/prefectures/")) return "competitions";
  if (pathname === "/injury" || pathname.startsWith("/injury/") || pathname === "/me/injury") return "injury";
  if (pathname === "/memo" || pathname.startsWith("/memo/") || pathname === "/me/sense") return "memo";
  if (pathname === "/me") return "me";
  return "";
}

const noSubscribe = () => () => {};
// クエリは useSearchParams ではなく Header と同じく location から読む。
// useSearchParams はレイアウトで使うと Suspense が要り、静的ページの最初の
// HTML に下部メニューと余白が入らず、JS 実行後に現れて高さがずれる (#2555)。
// サーバー側スナップショット "" で最初の HTML に含める。ページ移動のたびに
// 描き直されて読み直し、戻る・進む (popstate) でも読み直す。
// 同じページでクエリだけ変わる移動は popstate が出ないため、
// history.pushState / replaceState を検知して読み直す（#2557）。
const locationChangedEvent = "tt:location-changed";
let historyPatched = false;
function patchHistory() {
  if (historyPatched) return;
  historyPatched = true;
  for (const name of ["pushState", "replaceState"] as const) {
    const original = history[name];
    history[name] = function (this: History, ...args: Parameters<History[typeof name]>) {
      const result = original.apply(this, args);
      // Next は URL の更新を useInsertionEffect の中で呼ぶ。そこで同期にイベントを出すと
      // 描き直しの予約が挿入エフェクト中に入り、React（開発版）が警告するので、後ろにずらす。
      queueMicrotask(() => window.dispatchEvent(new Event(locationChangedEvent)));
      return result;
    };
  }
}
function subscribeLocationSearch(callback: () => void) {
  patchHistory();
  window.addEventListener("popstate", callback);
  window.addEventListener(locationChangedEvent, callback);
  return () => {
    window.removeEventListener("popstate", callback);
    window.removeEventListener(locationChangedEvent, callback);
  };
}
function useLocationSearch() {
  return useSyncExternalStore(subscribeLocationSearch, () => window.location.search, () => "");
}
function subscribeLastTab(callback: () => void) {
  window.addEventListener(lastTabChangedEvent, callback);
  window.addEventListener("storage", callback);
  return () => { window.removeEventListener(lastTabChangedEvent, callback); window.removeEventListener("storage", callback); };
}
const lastTabSnapshot = () => readLastTab() ?? "/coaching";
export function useCurrentMainTab(pathname: string) {
  const origin = useSyncExternalStore(noSubscribe, () => pathname === "/login" ? new URLSearchParams(window.location.search).get("next") ?? readAccountOrigin() : readAccountOrigin(), () => "/coaching");
  const last = useSyncExternalStore(subscribeLastTab, lastTabSnapshot, () => "/coaching");
  const own = activeMainTab(pathname);
  if (own && own !== "me") return own;
  if (pathname === "/login" || pathname === "/me" || pathname.startsWith("/me/") || pathname.startsWith("/admin")) {
    return activeMainTab(origin.split("?")[0]) || activeMainTab(last.split("?")[0]) || "coaching";
  }
  // 投稿などURLだけで所属を判断できない詳細は、最後に開いたタブの色を保つ。
  return activeMainTab(last.split("?")[0]) || "coaching";
}

const injuryGroupPathPattern = /^\/injury\/([^/]+)$/;

// ケガのグループの画面(/injury/hamstring-strain など)。「データ」の /injury/data は含まない。
function isInjuryGroupPath(pathname: string) {
  const code = injuryGroupPathPattern.exec(pathname)?.[1];
  return !!code && isInjuryBodyPart(code);
}

// マイページの中の画面(/me/profile など)。マイページ本体の /me は含まない。
function isMeSubPage(pathname: string) {
  return pathname.startsWith("/me/");
}

// タブから開いた先の画面は共通ヘッダーで戻る。
function isDetailPage(pathname: string) {
  return pathname === "/coaches" || pathname === "/coach" || pathname === "/admin" || pathname === "/practice" || pathname === "/referral" || pathname === "/player" ||
    ["/coaches/", "/coaching/", "/coach/", "/competitions/", "/prefectures/", "/guardian/", "/admin/"].some((prefix) => pathname.startsWith(prefix));
}

// ヘッダーの「＜」1回で、履歴の深さに関係なく /coach へ戻す画面。
// CoachSubpageShell を使うコーチの子画面と、依頼の詳細。
const coachChildPaths = new Set([
  "/coach/offers",
  "/coach/reviewing",
  "/coach/requests",
  "/coach/consultations",
  "/coach/contracts",
  "/coach/plans",
  "/coach/commerce",
  "/coach/payouts",
  "/coach/profile",
]);

export function isCoachChildPage(pathname: string) {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return coachChildPaths.has(path) || /^\/coach\/requests\/[^/]+$/.test(path);
}

export function headerBackFallback(pathname: string, signedIn = true) {
  // /me/install は未ログインでも開ける説明ページ。DM から直接着地した未ログインの人は
  // /me（ログイン画面行き）ではなくコーチタブへ戻す。
  if (pathname === "/me/install") return signedIn ? "/me" : "/coaching";
  if (pathname === "/admin") return "/me";
  if (pathname.startsWith("/admin/")) return "/admin";
  if (/^\/coaching\/personal\/plans\/[^/]+$/.test(pathname) || pathname.startsWith("/coaches/")) return "/coaching";
  if (pathname === "/coach/about") return "/coach/apply";
  if (isCoachChildPage(pathname) || pathname.startsWith("/coach/requests/")) return "/coach";
  if (pathname === "/coach" || pathname.startsWith("/coach/") || pathname.startsWith("/coaching/") || pathname === "/coaches") return "/coaching";
  if (pathname.startsWith("/competitions/")) return "/competitions";
  if (pathname.startsWith("/me/")) return "/me";
  if (pathname === "/referral" || pathname === "/player") return "/coaching";
  return "/coaching";
}

// ヘッダーを「戻る」ボタンだけにする画面。ロゴ・大会などのメニュー・通知は出さない。
// 下のメニューの「マイページ」から開いたログイン画面(next なし)は、ふつうのヘッダーのまま。
export function hasBackOnlyHeader(pathname: string, search = "") {
  if (isDetailPage(pathname)) return true;
  if (pathname === "/register" || pathname === "/register/sent" || pathname === "/reset-password" || pathname === "/reset-password/update") return true;
  if (pathname === "/login") return new URLSearchParams(search).has("next");
  if (isMeSubPage(pathname)) return true;
  return isInjuryGroupPath(pathname);
}

// ヘッダーを何も出さない画面。はじめに種目を決める画面と、新しいパスワードを決める画面
// (リンクの有効期限切れの案内も含む)は、ほかへ移らずにその場で済ませてもらう。
// mustSetProfile は、まだ種目を決めていない人のとき true。
export function hidesHeader(pathname: string, search = "", mustSetProfile = false) {
  if (pathname === "/reset-password/update") return true;
  return pathname === "/me/profile" && (mustSetProfile || new URLSearchParams(search).has("onboarding"));
}

// search は "?next=/upload" のような URL のクエリ部分。
export function showsBackButton(pathname: string, search = "") {
  if (isDetailPage(pathname)) return true;
  if (pathname === "/register" || pathname === "/register/sent" || pathname === "/reset-password" || pathname === "/reset-password/update") return true;
  // 投稿の＋などログインが要るページから送られてきたときは、元の画面に戻れるようにする。
  // 下のメニューのタブから開いたときは next が無いので、ロゴのままにする。
  if (pathname === "/login") return new URLSearchParams(search).has("next");
  if (pathname === "/upload") return true;
  if (isMeSubPage(pathname)) return true;
  if (pathname === "/guide" || pathname === "/guidelines" || pathname === "/terms" || pathname === "/privacy" || pathname === "/contact" || pathname === "/legal/commerce" || pathname === "/legal/platform" || pathname === "/legal/coach-privacy" || pathname === "/legal/coach-terms" || pathname === "/legal/coach-addendum" || pathname === "/legal/us-terms" || pathname === "/legal/us-privacy" || pathname === "/legal/consumer-health-data-privacy" || pathname === "/legal/japanese-documents" || pathname === "/legal/oss" || pathname === "/for-coaches") return true;
  if (pathname === "/competitions/major-hosts") return true;
  if (/^\/injury\/[^/]+\/(new|stage)$/.test(pathname)) return true;
  if (isInjuryGroupPath(pathname)) return true;
  if (pathname.startsWith("/posts/")) return true;
  if (pathname.startsWith("/reviews/")) return true;
  return false;
}

// 通知・マイページ・管理アイコンを戻るボタンと同じ画面条件で表示する。
export function showsHeaderAccountActions(pathname: string, search = "") {
  return !showsBackButton(pathname, search) || pathname === "/me" || isMeSubPage(pathname);
}

// 投稿はホームの「＋」から開く詳細画面なので、そこから先の作成画面でも下のメニューは出さない。
// ログイン画面では出す(ログインしていなければ、ホームとコーチ以外のタブはログイン画面に戻る)。
const bottomNavHidden = new Set([
  "/register",
  "/register/sent",
  "/reset-password",
  "/reset-password/update",
  "/upload",
  "/posts/new",
  "/posts/url",
  "/posts/video",
  "/posts/recruit",
  "/posts/practice",
]);

export function hidesBottomNav(pathname: string, search = "") {
  return bottomNavHidden.has(pathname) || isRegisterFlow(pathname, search);
}

// 選択中タブの背後で滑るガラスのピル（本体 #2417）。ピル幅は1タブ分から左右の内側余白0.5remを引いた幅で、
// 1タブ分の移動量はピル幅＋0.5rem（translateX の % はピル自身の幅基準）。left や width はアニメーションしない。
// index が負（所属タブが mainTabs に無い画面）のときは表示しない。
export function bottomNavPillStyle(index: number, count: number) {
  return {
    width: `calc(100% / ${count} - 0.5rem)`,
    transform: `translateX(calc(${Math.max(index, 0)} * (100% + 0.5rem)))`,
    opacity: index < 0 ? 0 : 1,
  };
}

export function BottomNav() {
  const pathname = usePathname();
  const search = useLocationSearch();
  const { session } = useAuth();
  const locale = useLocale();
  const guardedClick = useGuardedLinkClick();
  const current = useCurrentMainTab(pathname);
  // 起動スクリプトが付けた印（最初の描画から隠すための CSS 用）を遷移のたびに
  // 同期する。登録フローから出たら外し、メニューが戻るようにする（#2557）。
  const registerFlow = isRegisterFlow(pathname, search);
  useLayoutEffect(() => {
    if (registerFlow) document.documentElement.dataset.registerFlow = "1";
    else delete document.documentElement.dataset.registerFlow;
  }, [registerFlow]);
  if (hidesBottomNav(pathname, search)) return null;
  // ピルは pathname 変化（遷移完了）で動く。タップ直後には動かさない（離脱ガードで止まったときにピルだけ移るのを防ぐ）。
  const activeIndex = mainTabs.findIndex((tab) => tab.id === current);

  return (
    <>
      <div className="h-[calc(3.5rem+env(safe-area-inset-bottom))] md:hidden [body[data-comment-typing]_&]:hidden" aria-hidden data-bottom-nav-spacer="" />
      {/* 画面下端に固定した全幅バー。選択中タブの背後のピルだけが滑って移動する（本体 #2417）。 */}
      <nav
        className="fixed inset-x-0 bottom-0 z-30 border-t border-slate-500/25 bg-surface/90 backdrop-blur-md md:hidden [body[data-comment-typing]_&]:hidden [body:has([data-application]_input:focus,[data-application]_textarea:focus)_&]:hidden"
        // タブの内容は、セーフエリアの下余白から最大6pxを上へ回して 6px 下げる。合計高さは変えない（2026-12-10 運営者指示）（本体 #1506）。
        style={{
          paddingTop: "min(6px, env(safe-area-inset-bottom))",
          paddingBottom: "calc(env(safe-area-inset-bottom) - min(6px, env(safe-area-inset-bottom)))",
        }}
        aria-label={t(locale, "nav.main")}
        data-main-nav=""
      >
        <ul className={`relative mx-auto grid h-14 max-w-5xl ${mainTabs.length === 3 ? "grid-cols-3" : "grid-cols-4"}`}>
          {/* ul の子は li に限るため、ピルも li にする。absolute なのでグリッドの列には入らない。 */}
          <li
            aria-hidden
            data-bottom-nav-pill=""
            className="pointer-events-none absolute top-1 bottom-1 left-1 rounded-full border border-white/20 bg-white/15 shadow-[inset_0_1px_0_rgb(255_255_255/0.35)] transition-[transform,opacity] duration-[600ms] ease-[cubic-bezier(0.3,1.45,0.36,1)] motion-reduce:transition-none"
            style={bottomNavPillStyle(activeIndex, mainTabs.length)}
          />
          {mainTabs.map((tab) => {
            const Icon = tab.icon;
            const active = current === tab.id;
            const href = mainTabHref(tab.id, !!session);
            return (
              <li key={tab.id} className="relative z-10">
                <MainTabLink
                  pendingDelay={200}
                  prefetch={tab.id === "competitions" ? true : undefined}
                  href={href}
                  onClick={(event) => guardedClick(event, href)}
                  className={`flex h-14 min-h-11 flex-col items-center justify-center gap-0.5 text-xs transition-colors duration-150 active:bg-slate-500/15 ${
                    active ? "font-semibold text-blue-400" : "text-slate-200 hover:text-white"
                  }`}
                  aria-current={active ? "page" : undefined}
                >
                  <Icon className="size-5" strokeWidth={active ? 2.4 : 2} aria-hidden />
                  <span>{mainTabLabel(tab.id, locale)}</span>
                </MainTabLink>
              </li>
            );
          })}
        </ul>
      </nav>
    </>
  );
}
