"use client";

import { PageLoading } from "@/components/page-loading";

import { apiFetch } from "@/lib/api";
import { applyAppBadge, clearAppBadge } from "@/lib/app-badge";
import { formatRelativeTime } from "@/lib/format";
import { t, type I18nKey, type Locale } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import type { AppNotification, Meta, NotificationKind } from "@/lib/types";
import { Bell } from "lucide-react";
import Link from "next/link";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { AnchoredPanel } from "./anchored-panel";
import { useAuth } from "./auth-provider";

// ベルの種類ごとの表示名。API が個別の表題を付けた通知（title あり）はそちらを出す。
// 未訳の種類は日本語にフォールバックする（本体 #521）。
const labelKeys: Record<NotificationKind, I18nKey> = {
  recruitment_post: "notify.recruitment_post",
  comment: "notify.comment",
  comment_reply: "notify.comment_reply",
  post_like: "notify.post_like",
  practice_application: "notify.practice_application",
  practice_accepted: "notify.practice_accepted",
  practice_rate: "notify.practice_rate",
  injury_update: "notify.injury_update",
  review_offer: "notify.review_offer",
  review_offer_reminder: "notify.review_offer_reminder",
  review_accepted: "notify.review_accepted",
  review_nomination_ended: "notify.review_nomination_ended",
  review_expired: "notify.review_expired",
  review_returned: "notify.review_returned",
  review_clarify: "notify.review_clarify",
  review_clarified: "notify.review_clarified",
  review_info_request: "notify.review_info_request",
  review_resubmitted: "notify.review_resubmitted",
  review_resubmitted_after_accept: "notify.review_resubmitted_after_accept",
  review_withdrawn: "notify.review_withdrawn",
  review_helpful_ask: "notify.review_helpful_ask",
  message: "notify.message",
};

// 通知を開いたときの行き先。添削の通知は投稿ではなく、コーチ画面か依頼の画面へ。
function hrefFor(item: AppNotification) {
  // サイト内のパスだけを開く。
  if (item.url?.startsWith("/") && !item.url.startsWith("//")) return item.url;
  if (item.kind === "review_offer" || item.kind === "review_offer_reminder" ||
      item.kind === "review_resubmitted" || item.kind === "review_nomination_ended") return "/coach";
  if (item.kind === "review_clarify" && item.review_request_id) return `/coach/requests/${item.review_request_id}`;
  if (item.review_request_id) return `/coaching/requests/${item.review_request_id}`;
  // 行き先が何も無い旧データでも /posts/null にはしない（#1866）。
  return item.post_id ? `/posts/${item.post_id}` : "/";
}

// 通知本文・表題に生の内部ID（UUID等）が混ざっても画面に出さない（本体 #1842）。
// 生成側の文面は変えず、表示側でだけ取り除く。
export function sanitizeNotificationText(text: string): string {
  return text
    .replace(/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/g, "")
    .replace(/\b[0-9a-fA-F]{32,64}\b/g, "")
    .replace(/\(\s*\)/g, "")
    .replace(/[ \t]{2,}/g, " ")
    .replace(/\s+([、。,.!?])/g, "$1")
    .trim();
}

function labelFor(item: AppNotification, locale: Locale) {
  if (item.title) return sanitizeNotificationText(item.title);
  const key = labelKeys[item.kind];
  return key ? t(locale, key) : t(locale, "notify.title");
}

function badgeText(count: number) {
  if (count > 99) return "99+";
  return String(count);
}

export function NotificationBell() {
  const { session, token } = useAuth();
  const locale = useLocale();
  const panelID = useId();
  const rootRef = useRef<HTMLDivElement>(null);
  // 本体 #1009：未読件数・一覧・パネルの開閉は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す。
  // キーは利用者 ID（session がなければ token）。切替直後は前の利用者の分を出さず、パネルも閉じた扱いにする。
  // 同じ利用者の token 更新ではキーが変わらないので、消さずに取り直す。
  const userKey = token ? session?.user?.id ?? token : null;
  const [openFor, setOpenFor] = useState<string | null>(null);
  const [unreadState, setUnread] = useState<{ key: string | null; count: number }>({ key: null, count: 0 });
  const [itemsState, setItems] = useState<{ key: string | null; list: AppNotification[]; total: number | null }>({ key: null, list: [], total: null });
  const [loadingFor, setLoadingFor] = useState<string | null>(null);
  const [errorState, setError] = useState<{ key: string | null; text: string }>({ key: null, text: "" });
  const current = userKey !== null;
  const open = current && openFor === userKey;
  const unread = current && unreadState.key === userKey ? unreadState.count : 0;
  const items = current && itemsState.key === userKey ? itemsState.list : [];
  const itemsTotal = current && itemsState.key === userKey ? itemsState.total : null;
  const loading = current && loadingFor === userKey;
  const error = current && errorState.key === userKey ? errorState.text : "";
  // 取得結果が返った時点の利用者。切替前に出した取得の結果は、ベルにもアプリバッジにも写さない。
  const keyRef = useRef(userKey);
  useEffect(() => {
    const previous = keyRef.current;
    keyRef.current = userKey;
    // 別の利用者に切り替わったら、新しい取得が返るまでアプリバッジの前の件数を消しておく。
    // ログアウト（userKey なし）のときは下の effect が消す。
    if (previous && userKey && previous !== userKey) void clearAppBadge();
  }, [userKey]);
  // タブに戻ったときの読み直しは、effect を作った時点ではなく、いま開いているかで決める。
  const openRef = useRef(false);
  useEffect(() => {
    openRef.current = open;
  }, [open]);

  const load = useCallback(
    (list: boolean) => {
      if (!token || !userKey) return;
      const key = userKey;
      apiFetch<{ notifications: AppNotification[]; unread_count: number; badge_count?: number; meta: Meta }>(
        `/v1/me/notifications?per_page=${list ? 20 : 1}`,
        { token },
      )
        .then((data) => {
          if (keyRef.current !== key) return;
          setUnread({ key, count: data.unread_count ?? 0 });
          // バッジはベルの未読数ではなく、ベル＋既読にできるコーチング未読の数（badge_count、#1142・#2408）から写す。
          // ローカルで増減を数えない。badge_count が無い応答（旧 API）では unread_count で代用しない
          // （プッシュで付いたコーチング込みのバッジを消してしまうため）。その場合は無操作になる。
          void applyAppBadge(data.badge_count);
          if (list) {
            setItems({ key, list: data.notifications ?? [], total: typeof data.meta?.total === "number" ? data.meta.total : null });
            setError({ key, text: "" });
          }
        })
        .catch(() => {
          if (keyRef.current !== key) return;
          if (list) setError({ key, text: t(locale, "notify.loadError") });
        })
        .finally(() => {
          if (list) setLoadingFor((value) => (value === key ? null : value));
        });
    },
    [token, userKey, locale],
  );

  useEffect(() => {
    // 未ログイン状態ではバッジを付けない。ログアウト時は消す。
    if (!token) {
      void clearAppBadge();
      return;
    }
    const refresh = () => {
      if (document.visibilityState === "visible") load(openRef.current);
    };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1009）。
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) load(openRef.current);
    };
    // 初回は即フェッチ、以降はフォアグラウンド復帰時
    load(openRef.current);
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token, userKey]);

  async function markRead(id: string) {
    if (!token) return;
    try {
      await apiFetch(`/v1/me/notifications/${id}/read`, { method: "POST", token });
      setItems((state) => ({ ...state, list: state.list.map((item) => (item.id === id ? { ...item, read: true } : item)) }));
      setUnread((state) => ({ ...state, count: Math.max(0, state.count - 1) }));
      // バッジは正本の最新数で付け直す。
      load(false);
    } catch {
      setError({ key: userKey, text: t(locale, "notify.readError") });
    }
  }

  async function markAll() {
    if (!token) return;
    try {
      await apiFetch("/v1/me/notifications/read", { method: "POST", token });
      setItems((state) => ({ ...state, list: state.list.map((item) => ({ ...item, read: true })) }));
      setUnread((state) => ({ ...state, count: 0 }));
      // バッジは正本の最新数で付け直す。
      load(false);
    } catch {
      setError({ key: userKey, text: t(locale, "notify.readError") });
    }
  }

  const label = unread > 0 ? t(locale, "notify.unread", { count: badgeText(unread) }) : t(locale, "notify.title");

  return (
    <div ref={rootRef} className="relative">
      <button
        type="button"
        aria-label={label}
        aria-expanded={open}
        aria-controls={panelID}
        onClick={() => {
          const willOpen = !open;
          if (willOpen && items.length === 0) setLoadingFor(userKey);
          if (willOpen) load(true);
          setOpenFor(willOpen ? userKey : null);
        }}
        className={`relative inline-flex size-11 items-center justify-center rounded-full transition active:scale-[0.98] ${open ? "bg-white/20 text-white" : "text-slate-300 hover:bg-white/16"}`}
      >
        <Bell className="size-5" strokeWidth={2} aria-hidden />
        {unread > 0 ? (
          <span className="absolute top-1 right-1 inline-flex min-w-4 items-center justify-center rounded-full bg-red-600 px-1 text-xs leading-4 font-semibold text-pure-white">
            {badgeText(unread)}
          </span>
        ) : null}
      </button>
      <AnchoredPanel
        open={open}
        anchorRef={rootRef}
        panelID={panelID}
        onClose={() => setOpenFor(null)}
        className="w-80 max-w-[calc(100vw-2rem)] overflow-hidden rounded-xl border border-white/20 bg-surface shadow-xl"
      >
          <div className="flex items-center justify-between border-b border-white/20 px-3 py-2">
            <p className="text-sm font-semibold text-slate-100">{t(locale, "notify.title")}</p>
            {unread > 0 ? (
              <button type="button" onClick={() => void markAll()} className="text-xs text-blue-400 transition hover:underline active:text-blue-300">
                {t(locale, "notify.markAll")}
              </button>
            ) : null}
          </div>
          {loading && items.length === 0 ? <PageLoading label={t(locale, "common.loading")} /> : null}
          {error ? (
            <div className="space-y-2 px-3 py-3">
              <p role="alert" className="text-sm text-red-400">{error}</p>
              <button
                type="button"
                className="rounded-full border border-slate-500 px-3 py-1.5 text-xs text-slate-100 transition-colors hover:border-blue-400 hover:text-white active:scale-[0.98]"
                onClick={() => { if (items.length === 0) setLoadingFor(userKey); load(true); }}
              >
                {t(locale, "notify.retry")}
              </button>
            </div>
          ) : null}
          {!loading && !error && items.length === 0 ? (
            <p className="px-3 py-6 text-center text-sm text-slate-200">{t(locale, "notify.empty")}</p>
          ) : null}
          {items.length > 0 ? (
            <ul className="max-h-96 overflow-y-auto">
              {items.map((item) => {
                const content = (
                  <>
                    <p className={`text-sm ${item.read ? "font-normal text-slate-300" : "font-bold text-white"}`}>
                      <span className={`mr-2 inline-block rounded-full px-2 py-0.5 text-xs ${item.read ? "bg-white/10 text-slate-400" : "bg-sky-300 text-slate-950"}`}>{item.read ? t(locale, "notify.read") : t(locale, "notify.unreadLabel")}</span>
                      {labelFor(item, locale)}
                      {item.post_title && sanitizeNotificationText(item.post_title) ? `: ${sanitizeNotificationText(item.post_title)}` : ""}
                    </p>
                    {item.body && sanitizeNotificationText(item.body) ? <p className="mt-1 text-xs text-slate-300">{sanitizeNotificationText(item.body)}</p> : null}
                    {item.link_gone ? <p className="mt-1 text-xs text-slate-400">{t(locale, "notify.linkGone")}</p> : null}
                    <p className="mt-1 text-xs text-slate-200">{formatRelativeTime(item.created_at)}</p>
                  </>
                );
                return (
                  <li key={item.id} className={item.read ? "border-l-4 border-transparent bg-white/5" : "border-l-4 border-sky-300 bg-sky-400/20"}>
                    {item.link_gone ? (
                      // 行き先の契約が相手の退会で消えている。開くとエラーになるのでリンクにせず、押したら既読にするだけ。
                      // パネルは閉じない（その場で「既読」に変わるのを見せる）。
                      <button
                        type="button"
                        data-testid="notification-link-gone"
                        onClick={() => {
                          if (!item.read) void markRead(item.id);
                        }}
                        className="block w-full px-3 py-3 text-left transition-colors hover:bg-white/16 active:bg-slate-500/15"
                      >
                        {content}
                      </button>
                    ) : (
                      <Link
                        href={hrefFor(item)}
                        onClick={() => {
                          setOpenFor(null);
                          if (!item.read) void markRead(item.id);
                        }}
                        className="block px-3 py-3 transition-colors hover:bg-white/16 active:bg-slate-500/15"
                      >
                        {content}
                      </Link>
                    )}
                  </li>
                );
              })}
            </ul>
          ) : null}
          {itemsTotal !== null && itemsTotal > items.length ? (
            <p className="border-t border-white/20 px-3 py-2 text-xs text-slate-300">{t(locale, "notify.latestOnly", { count: items.length, total: itemsTotal })}</p>
          ) : null}
      </AnchoredPanel>
    </div>
  );
}
