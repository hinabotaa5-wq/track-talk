"use client";

import Link from "next/link";
import { MainTabLink } from "./main-tab-link";
import { ChevronLeft } from "lucide-react";
import { useAuth } from "./auth-provider";
import { HeaderAccountPanel } from "./header-account-panel";
import { AppLogo } from "./app-icon-mark";
import { FeedbackBox } from "./feedback-box";
import { InstagramLink } from "./instagram-link";
import { NotificationBell } from "./notification-bell";
import { useCurrentMainTab, headerBackFallback, isCoachChildPage, hasBackOnlyHeader, hidesHeader, mainTabHref, mainTabs, showsBackButton, showsHeaderAccountActions } from "./bottom-nav";
import { useGuardedLinkClick, useLeaveGuard } from "./leave-guard";
import { useHeaderBackDestination } from "./header-back-override";
import { trackHeaderHistory } from "@/lib/header-history";
import { afterStartup } from "@/lib/after-startup";
import { markLinkPending, useIsLinkPending } from "@/lib/pending-link";
import { mainTabLabel, t } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import { profileIncomplete } from "@/lib/profile-gate";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useRef, useSyncExternalStore } from "react";

// useSearchParams はレイアウトで使うと Suspense が要り、全ページが動的になるので、ここでは location から読む。
// パスが変わるたびに Header は描き直されるので、その時点のクエリが取れる。
const noSubscribe = () => () => {};
function useLocationSearch() {
  return useSyncExternalStore(noSubscribe, () => window.location.search, () => "");
}

export function Header() {
  const { session, profile } = useAuth();
  const router = useRouter();
  const pathname = usePathname();
  const search = useLocationSearch();
  const showBack = showsBackButton(pathname, search);
  const showHeaderAccountActions = showsHeaderAccountActions(pathname, search);
  const backOnly = hasBackOnlyHeader(pathname, search);
  const { confirmLeave } = useLeaveGuard();
  const backDestination = useHeaderBackDestination(pathname);
  const guardedClick = useGuardedLinkClick();

  const history = useRef<ReturnType<typeof trackHeaderHistory> | null>(null);
  useEffect(() => {
    let active = true;
    let tracker: ReturnType<typeof trackHeaderHistory> | undefined;
    // 親の Next.js Router が History API を準備したあとに追跡を始める。
    // Strict Mode の破棄された初回エフェクトでは登録しない。
    queueMicrotask(() => {
      if (!active) return;
      tracker = trackHeaderHistory(window.history, window.location);
      history.current = tracker;
    });
    return () => {
      active = false;
      tracker?.dispose();
      history.current = null;
    };
  }, []);

  // 戻り先の決定は従来どおり。先読みと読み込み表示のために、行き先のパスも同じ判定で返す。
  // 画面内の段階戻し（関数）だけは移動しないので、パスは null で読み込み表示も出さない。
  function resolveBack(): { path: string | null; run: () => void } {
    if (typeof backDestination === "function") return { path: null, run: backDestination };
    if (backDestination) return { path: backDestination, run: () => router.push(backDestination) };
    if (/^\/coaching\/requests\/[^/]+(\/feedback)?$/.test(pathname)) return { path: "/coaching", run: () => router.replace("/coaching") };
    if (pathname === "/coach/apply") return { path: "/coach", run: () => router.replace("/coach") };
    if (pathname === "/coach/about") return { path: "/coach/apply", run: () => router.replace("/coach/apply") };
    if (isCoachChildPage(pathname)) return { path: "/coach", run: () => router.replace("/coach") };
    const previousPath = history.current?.previousPath() ?? "";
    // 返却済みの依頼詳細や、子画面から戻ったときに重複した /coach へは戻らない。
    const repeatsCoachDashboard = pathname === "/coach" && previousPath === "/coach";
    if (history.current?.canGoBack(!!session) && !isCoachChildPage(previousPath) && !repeatsCoachDashboard) {
      return { path: previousPath || null, run: () => router.back() };
    }
    // ログインを挟むと履歴が切れ、申込みフォームから戻るとカルーセル先頭になって
    // 選び直しになっていた（本体 #2282）。指定コーチがあればそのスライドへ戻す。
    if (pathname === "/coaching/new") {
      const coach = new URLSearchParams(search).get("coach")?.trim();
      if (coach) {
        const path = `/coaching?coach=${encodeURIComponent(coach)}`;
        return { path, run: () => router.replace(path) };
      }
    }
    const fallback = headerBackFallback(pathname, !!session);
    return { path: fallback, run: () => router.replace(fallback) };
  }

  const backPending = useIsLinkPending("header-back");

  // コーチ・選手の専用画面（入れ子含む）では、戻り先を空き時間に先読みしておく（#2102）。
  // 戻り先もログイン必須の動的画面で、押してからサーバー往復が始まると無反応に見えていた。
  // 先読みはこの範囲だけに絞り、他の画面の通信は増やさない。
  const prefetchBackTarget =
    showBack &&
    (/^\/coach(\/|$)/.test(pathname) ||
      pathname === "/player" ||
      /^\/me\/(coaching|push)(\/|$)/.test(pathname) ||
      /^\/coaching\/(requests|personal|support-consults)(\/|$)/.test(pathname));
  useEffect(() => {
    if (!prefetchBackTarget) return;
    return afterStartup(() => {
      const { path } = resolveBack();
      if (path && path !== pathname && typeof router.prefetch === "function") router.prefetch(path);
    });
    // resolveBack は pathname・session・backDestination から決まる。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [prefetchBackTarget, pathname, session, backDestination, router]);

  function goBack() {
    const go = () => {
      const { path, run } = resolveBack();
      // タブと同じ読み込み表示を、押した瞬間から出す。確認ダイアログで止まるときは出さない。
      if (path) markLinkPending("header-back", path);
      run();
    };
    if (!confirmLeave(go)) go();
  }

  const current = useCurrentMainTab(pathname);
  const locale = useLocale();

  // ヘッダーを出さない画面でも、iPhone の上の切り欠きに中身が重ならないよう余白だけ残す。
  if (hidesHeader(pathname, search, profileIncomplete(profile))) return <div aria-hidden style={{ paddingTop: "env(safe-area-inset-top)" }} />;

  return (
    // 1 割でも透けると、下に流れた文字が blur でにじんでヘッダーがぼやけて見える。
    // blur は使わず、背景と同じ色で完全にふさぐ。
    <header
      className="sticky top-0 z-40 border-b border-white/15 bg-background"
      style={{ paddingTop: "env(safe-area-inset-top)" }}
    >
      <div className="mx-auto flex max-w-5xl items-center justify-between gap-4 px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-4">
          {showBack ? (
            <button
              type="button"
              onClick={goBack}
              aria-label={t(locale, "common.back")}
              aria-busy={backPending || undefined}
              className={`-ml-2 inline-flex size-10 shrink-0 items-center justify-center rounded-full hover:bg-white/16 transition active:scale-[0.98] ${backPending ? "text-blue-300" : "text-slate-300"}`}
            >
              <ChevronLeft className="size-6" strokeWidth={2.4} aria-hidden />
            </button>
          ) : (
            <Link prefetch={false} href="/coaching" onClick={(event) => guardedClick(event, "/coaching")} aria-label="TrackTalk" className="group flex items-center transition active:scale-[0.98]">
              <AppLogo />
            </Link>
          )}
        </div>
        {backOnly ? (
          // 依頼詳細では通知ベルだけ出す（本体 #2282。完了直後に未読が分かる入口が無かった）。
          session && /^\/coaching\/requests\/[^/]+$/.test(pathname) ? <NotificationBell /> : null
        ) : (
          <div className="flex shrink-0 items-center gap-1">
            <nav className="hidden items-center gap-1 md:flex" aria-label={t(locale, "nav.main")} data-main-nav="">
              {mainTabs.map((tab) => {
                const Icon = tab.icon;
                const active = current === tab.id;
                return (
                  <MainTabLink
                    key={tab.id}
                    href={mainTabHref(tab.id, !!session)}
                    onClick={(event) => guardedClick(event, mainTabHref(tab.id, !!session))}
                    aria-current={active ? "page" : undefined}
                    className={`inline-flex items-center gap-1.5 rounded-full px-3 py-2 text-sm transition active:scale-[0.98] ${
                      active
                        ? "bg-blue-500/15 font-semibold text-blue-300"
                        : "text-slate-200 hover:bg-blue-500/10 hover:text-blue-300"
                    }`}
                  >
                    <Icon className="size-4" strokeWidth={active ? 2.4 : 2} aria-hidden />
                    <span>{mainTabLabel(tab.id, locale)}</span>
                  </MainTabLink>
                );
              })}
            </nav>
            {showHeaderAccountActions ? <InstagramLink /> : null}
            {session && showHeaderAccountActions ? (
              <>
                <FeedbackBox />
                <NotificationBell />
              </>
            ) : null}
            {showHeaderAccountActions ? (
              <HeaderAccountPanel key={`me:${pathname}`} signedIn={!!session} label={mainTabLabel("me", locale)} />
            ) : null}
          </div>
        )}
      </div>
    </header>
  );
}
