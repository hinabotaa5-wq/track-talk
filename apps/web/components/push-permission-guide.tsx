"use client";
import { L } from "@/lib/i18n";

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Bell } from "lucide-react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { afterStartup } from "@/lib/after-startup";
import { trackEvent } from "@/lib/analytics";
import { detectInstallPlatform } from "@/lib/install-guide";
import { pushSupported, readPushSubscription, registerPushSubscription } from "@/lib/push";
import { useActionLock } from "@/lib/use-action-lock";

// 「あとで」の再表示条件（#2098）：止めるのは自動表示（ホーム・添削申込み完了）だけで、
// 7日間は自動で出さない。7日過ぎれば次の自動表示の機会にまた出る（ホームで一度見たきり
// 二度と出ない、にはしない）。マイページ・通知設定から自分で開く手動表示は、
// 「あとで」の期間中でもいつでも開けて、その場で通知をオンにできる。
const snoozeMs = 7 * 24 * 60 * 60 * 1000;
// 申込み完了直後は完了内容を先に読めるよう、自動表示を3秒遅らせる（本体 #2282）。
export const completedReviewGuideDelayMs = 3_000;
const modalSelector = 'dialog[open], [aria-modal="true"]';
type Status = NotificationPermission | "install" | "unsupported";
type Sheet = "default" | "install" | "denied";

function platform() {
  return detectInstallPlatform(navigator.userAgent, navigator.maxTouchPoints);
}

function permissionStatus(): Status {
  if (window.Notification?.permission === "denied") return "denied";
  if (platform().startsWith("ios") &&
      !(navigator as Navigator & { standalone?: boolean }).standalone &&
      !window.matchMedia("(display-mode: standalone)").matches) return "install";
  return pushSupported() ? Notification.permission : "unsupported";
}

function storageKey(userId: string, kind: "default" | "install") {
  return `tracktalk:push-guide:${kind}:${userId}`;
}

function snoozed(key: string) {
  const until = Number(localStorage.getItem(`${key}:snoozed-until`));
  return Date.now() < until;
}

function PushGuideSheet({
  kind, reviewCompletion, busy, message, showSettingsLink, onAccept, onClose,
}: {
  kind: Sheet;
  reviewCompletion: boolean;
  busy: boolean;
  message: string;
  // マイページの「通知設定」から開いたときは、シートで終わらせずトグル画面へも辿れるようにする。
  showSettingsLink?: boolean;
  onAccept: () => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const counted = useRef(false);
  const titleId = useId();
  const bodyId = useId();

  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    element?.querySelector<HTMLElement>("[data-push-guide-close]")?.focus();
    if (!counted.current) {
      counted.current = true;
      trackEvent("push_guide_shown");
    }
    return () => { element?.close(); };
  }, []);

  const denied = kind === "denied";
  const install = kind === "install";
  const device = platform();

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      aria-describedby={bodyId}
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onClose();
      }}
      className="fixed inset-x-0 top-auto bottom-0 m-0 mx-auto max-h-[90dvh] w-full max-w-md overflow-y-auto rounded-t-3xl border border-white/20 bg-slate-900 p-5 pb-[calc(1.25rem+env(safe-area-inset-bottom))] text-slate-100 shadow-2xl backdrop:bg-black/60 sm:inset-y-0 sm:my-auto sm:rounded-3xl sm:pb-5"
    >
      <div className="space-y-3">
        <span className="inline-flex size-10 items-center justify-center rounded-full bg-blue-500/20 text-blue-200">
          <Bell aria-hidden className="size-5" />
        </span>
        <h2 id={titleId} className="text-lg font-bold">
          {denied ? L("通知がオフになっています") : install ? L("ホーム画面に追加して通知を受け取る") : reviewCompletion ? L("返信が届いたら、すぐお知らせします") : L("返信やお知らせを、すぐ受け取れます")}
        </h2>
        <div id={bodyId} className="space-y-2 text-sm leading-relaxed text-slate-300">
          {denied ? (
            <ol className="list-decimal space-y-1 pl-5">
              <li>{device === "other" ? L("ブラウザで TrackTalk を開く") : L("端末の「設定」を開く")}</li>
              <li>{device === "other" ? L("アドレスバーのサイト設定を開く") : (device === "android" || device === "android-other") ? L("「アプリ」から TrackTalk を選ぶ") : L("TrackTalk を選ぶ")}</li>
              <li>{L("「通知」を許可する")}</li>
            </ol>
          ) : install ? (
            <>
            {/* iPhone・iPad はホーム画面に追加したアプリからしか通知を許可できないので、
                ここでは「通知を受け取る」ボタンは出さず、追加の手順だけを案内する。 */}
            <p>{L("iPhone・iPadでは、ホーム画面に追加したアプリからだけ通知を許可できます。")}</p>
            <ol className="list-decimal space-y-1 pl-5">
              <li>{device === "ios-other" ? L("Safari で TrackTalk を開き、アドレスバー左の「≡」から「共有」を開く") : L("Safari で、アドレスバー左の「≡」から「共有」を開く")}</li>
              <li>{L("「ホーム画面に追加」を選び、「追加」をタップ")}</li>
              <li>{L("ホーム画面の TrackTalk を開く")}</li>
            </ol>
            </>
          ) : reviewCompletion ? (
            <p>{L("コーチが添削を返したら通知します。あとから設定でいつでも切れます。")}</p>
          ) : (
            <p>{L("あなたの投稿へのコメントやコメントへの返信、運営からのお知らせがこの端末に届きます。あとからマイページで変更できます。")}</p>
          )}
        </div>
        {message ? <p role="status" className="text-sm text-slate-200">{message}</p> : null}
        <div className="flex flex-col gap-2 pt-1">
          {kind === "default" ? (
            <Button type="button" className="min-h-11" onClick={onAccept} disabled={busy}>{L("通知を受け取る")}</Button>
          ) : null}
          {showSettingsLink ? (
            <Link
              href="/me/push"
              onClick={onClose}
              className="inline-flex min-h-11 items-center justify-center rounded-md border border-white/25 px-4 py-2 text-sm font-semibold text-slate-100 transition hover:bg-white/10 active:scale-[0.98]"
            >
              {L("通知設定を開く")}
            </Link>
          ) : null}
          <Button type="button" className="min-h-11" variant="secondary" onClick={onClose} disabled={busy} data-push-guide-close>
            {denied ? L("閉じる") : L("あとで")}
          </Button>
        </div>
      </div>
    </dialog>
  );
}

export function PushPermissionGuide({
  userId, home = false, completedReviewId, onEnabled, renderControl,
}: {
  userId: string;
  token?: string;
  home?: boolean;
  onEnabled?: () => void;
  renderControl?: (status: Status | null, activate: () => void, busy: boolean) => ReactNode;
  completedReviewId?: string;
}) {
  const [status, setStatus] = useState<Status | null>(null);
  const [sheet, setSheet] = useState<Sheet | null>(null);
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    const sync = () => setStatus(permissionStatus());
    sync();
    window.addEventListener("focus", sync);
    window.addEventListener("appinstalled", sync);
    document.addEventListener("visibilitychange", sync);
    return () => {
      window.removeEventListener("focus", sync);
      window.removeEventListener("appinstalled", sync);
      document.removeEventListener("visibilitychange", sync);
    };
  }, []);

  useEffect(() => {
    if ((!home && !completedReviewId) || (status !== "default" && status !== "install")) return;
    const kind = status;
    const key = storageKey(userId, kind);
    let active = true;
    const readyAt = completedReviewId ? Date.now() + completedReviewGuideDelayMs : 0;
    const observer = new MutationObserver(tryOpen);
    function tryOpen() {
      if (!active || Date.now() < readyAt || document.visibilityState === "hidden" || document.querySelector(modalSelector)) return;
      observer.disconnect();
      document.removeEventListener("visibilitychange", tryOpen);
      try {
        // 「あとで」から7日間は自動表示しない（ホーム・申込み完了とも）。
        // 添削申込み完了のシートは同じ申込みで一度だけ。ホームのシートは一度見ても
        // 永久には止めず、自動表示は7日に一度まで（閉じずに離れた場合も次回すぐ出さない）。
        if (permissionStatus() !== status || snoozed(key)) return;
        if (completedReviewId) {
          const seenKey = `${key}:review:${completedReviewId}`;
          if (localStorage.getItem(seenKey)) return;
          localStorage.setItem(seenKey, "1");
        } else {
          const shownAt = Number(localStorage.getItem(`${key}:home-shown-at`));
          if (shownAt > 0 && Date.now() - shownAt < snoozeMs) return;
          localStorage.setItem(`${key}:home-shown-at`, String(Date.now()));
        }
        setSheet(kind);
      } catch {
        // 保存できない環境で毎回自動表示しない。
      }
    }
    let delayTimer: ReturnType<typeof setTimeout> | undefined;
    const cancel = afterStartup(() => {
      const existing = status === "default" ? readPushSubscription() : Promise.resolve(null);
      void existing.then((subscription) => {
        if (!active || subscription) return;
        observer.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["open", "aria-modal"] });
        document.addEventListener("visibilitychange", tryOpen);
        if (completedReviewId) {
          delayTimer = setTimeout(tryOpen, completedReviewGuideDelayMs);
        } else {
          tryOpen();
        }
      }).catch(() => {});
    });
    return () => {
      active = false;
      cancel();
      clearTimeout(delayTimer);
      observer.disconnect();
      document.removeEventListener("visibilitychange", tryOpen);
    };
  }, [completedReviewId, home, status, userId]);

  function later() {
    if (sheet === "default" || sheet === "install") {
      try {
        localStorage.setItem(`${storageKey(userId, sheet)}:snoozed-until`, String(Date.now() + snoozeMs));
      } catch {
        // 保存できなくても案内は閉じられる。
      }
      trackEvent("push_guide_later");
    }
    setMessage("");
    setSheet(null);
  }

  async function enable(fromSheet: boolean) {
    const current = permissionStatus();
    if (current !== "granted" && !(fromSheet && current === "default")) {
      setStatus(current);
      setSheet(current === "denied" && !home && !completedReviewId ? "denied" : null);
      return;
    }
    if (!acquire()) return;
    setMessage("");
    try {
      if (fromSheet) trackEvent("push_guide_accept");
      if (current === "default") {
        const result = await Notification.requestPermission();
        setStatus(result);
        if (result === "granted") trackEvent("push_permission_granted");
        if (result === "denied") trackEvent("push_permission_denied");
        if (result !== "granted") {
          setSheet(null);
          return;
        }
      }
      await registerPushSubscription(userId);
      setSheet(null);
      onEnabled?.();
      setMessage(L("この端末で通知を受け取れるようになりました"));
    } catch {
      setMessage(L("通知を設定できませんでした。もう一度お試しください。"));
    } finally {
      release();
    }
  }

  async function activate() {
    const current = permissionStatus();
    setStatus(current);
    setMessage("");
    if (document.querySelector(modalSelector)) return;
    if (current === "denied") {
      setSheet("denied");
      return;
    }
    if (current === "unsupported") return;
    if (current === "granted") {
      await enable(false);
      return;
    }
    // 自分で開いたときは「あとで」の期間中でも止めない（止めるのは自動表示だけ）。
    try {
      if (current === "default" && await readPushSubscription()) return;
      if (permissionStatus() === current && !document.querySelector(modalSelector)) setSheet(current);
    } catch {
      setMessage(L("通知の状態を確認できませんでした。もう一度お試しください。"));
    }
  }

  return (
    <>
      {renderControl?.(status, () => void activate(), pending)}
      {sheet ? (
        <PushGuideSheet kind={sheet} reviewCompletion={Boolean(completedReviewId)} busy={pending} message={message} showSettingsLink={Boolean(renderControl)} onAccept={() => void enable(true)} onClose={later} />
      ) : message && !home ? (
        <p role="status" className="px-4 py-2 text-sm text-slate-300">{message}</p>
      ) : null}
    </>
  );
}
