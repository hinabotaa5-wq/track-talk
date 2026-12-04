"use client";
import { L } from "@/lib/i18n";

import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { usePathname } from "next/navigation";
import { Download, X } from "lucide-react";
import {
  detectInstallPlatform,
  installGuideOpenEvent,
  installGuideSessionCountedKey,
  installGuideStorageKey,
  installGuideVisitCountStorageKey,
  isDismissed,
  isInstallGuideSecondVisitOrLater,
  nextInstallGuideVisitCount,
  parseInstallGuideVisitCount,
  type InstallPlatform,
} from "@/lib/install-guide";
import { AppIconMark } from "./app-icon-mark";
import { Button } from "./ui/button";
import { hidesBottomNav } from "./bottom-nav";
import {
  AndroidAddArt,
  AndroidMenuArt,
  IosAddToHomeArt,
  IosConfirmArt,
  IosShareButtonArt,
  OpenInSafariArt,
} from "./install-guide-art";

type InstallPromptEvent = Event & {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
};

type Step = { title: string; body: string; art: ReactNode };

function stepsFor(platform: InstallPlatform): Step[] {
  if (platform === "ios-safari") {
    return [
      { title: L("「共有」を開く"), body: L("画面下のアドレスバー左にある「≡」をタップし、出てきたメニューの一番上の「共有」をタップします。画面下に共有マーク（四角から上に出る矢印）が見える場合は、そのマークでも開けます。"), art: <IosShareButtonArt /> },
      { title: L("「ホーム画面に追加」を選ぶ"), body: L("一覧の「ページを検索」の下にあります。右側の「＋」マークが目印です。"), art: <IosAddToHomeArt /> },
      { title: L("右上の「追加」をタップ"), body: L("ホーム画面に TrackTalk のアイコンができます。"), art: <IosConfirmArt /> },
    ];
  }
  if (platform === "ios-other") {
    return [
      { title: L("まず Safari で開く"), body: L("いまのブラウザでは追加できません。このページの URL をコピーして、Safari で開き直してください。"), art: <OpenInSafariArt /> },
      ...stepsFor("ios-safari"),
    ];
  }
  if (platform === "android") {
    return [
      { title: L("右上のメニュー(︙)をタップ"), body: L("Chrome の画面右上にあります。"), art: <AndroidMenuArt /> },
      { title: L("「ホーム画面に追加」を選ぶ"), body: L("「アプリをインストール」と表示される場合もあります。"), art: <AndroidAddArt /> },
    ];
  }
  return [];
}

function readDismissedAt() {
  try {
    const raw = localStorage.getItem(installGuideStorageKey);
    return raw === null ? null : Number(raw);
  } catch {
    return null;
  }
}

function saveDismissedAt() {
  try {
    localStorage.setItem(installGuideStorageKey, String(Date.now()));
  } catch {
    // 保存できない環境では、次回も案内を出すだけ。
  }
}

function isStandalone() {
  const nav = navigator as Navigator & { standalone?: boolean };
  return nav.standalone === true || window.matchMedia("(display-mode: standalone)").matches;
}

export function InstallGuide() {
  const pathname = usePathname();
  const [platform, setPlatform] = useState<InstallPlatform | null>(null);
  const [standalone, setStandalone] = useState(false);
  const [dismissed, setDismissed] = useState(true);
  const [visitCount, setVisitCount] = useState(0);
  const [open, setOpen] = useState(false);
  const [prompt, setPrompt] = useState<InstallPromptEvent | null>(null);

  useEffect(() => {
    function countVisit() {
      try {
        const previous = parseInstallGuideVisitCount(localStorage.getItem(installGuideVisitCountStorageKey));
        try {
          if (sessionStorage.getItem(installGuideSessionCountedKey) === "1") return previous;
          // タブに記録できることを確認してから訪問回数を進める。
          sessionStorage.setItem(installGuideSessionCountedKey, "1");
        } catch {
          return previous;
        }

        const next = nextInstallGuideVisitCount(previous);
        if (next !== previous) {
          try {
            localStorage.setItem(installGuideVisitCountStorageKey, String(next));
          } catch {
            sessionStorage.removeItem(installGuideSessionCountedKey);
            return 1;
          }
        }
        return next;
      } catch {
        return 1;
      }
    }

    function sync() {
      setPlatform(detectInstallPlatform(navigator.userAgent, navigator.maxTouchPoints));
      setStandalone(isStandalone());
      setDismissed(isDismissed(readDismissedAt(), Date.now()));
      setVisitCount(countVisit());
    }
    sync();

    function onPrompt(event: Event) {
      event.preventDefault();
      setPrompt(event as InstallPromptEvent);
    }
    function onInstalled() {
      setStandalone(true);
      setOpen(false);
    }
    function onOpen() {
      setOpen(true);
    }
    window.addEventListener("beforeinstallprompt", onPrompt);
    window.addEventListener("appinstalled", onInstalled);
    window.addEventListener(installGuideOpenEvent, onOpen);
    return () => {
      window.removeEventListener("beforeinstallprompt", onPrompt);
      window.removeEventListener("appinstalled", onInstalled);
      window.removeEventListener(installGuideOpenEvent, onOpen);
    };
  }, []);

  const close = useCallback(() => {
    setOpen(false);
    setDismissed(true);
    saveDismissedAt();
  }, []);

  useEffect(() => {
    if (!open) return;
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") close();
    }
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    window.addEventListener("keydown", onKey);
    return () => {
      document.body.style.overflow = prev;
      window.removeEventListener("keydown", onKey);
    };
  }, [open, close]);

  async function install() {
    if (!prompt) return;
    await prompt.prompt();
    const { outcome } = await prompt.userChoice;
    setPrompt(null);
    if (outcome === "accepted") setOpen(false);
  }

  if (platform === null || standalone) return null;

  const steps = stepsFor(platform);
  const showBanner = platform !== "other" && !dismissed && !open && pathname !== "/me/install"
    && isInstallGuideSecondVisitOrLater(visitCount);
  const navHidden = hidesBottomNav(pathname);

  return (
    <>
      {showBanner ? (
        <div
          className={`install-guide-banner fixed inset-x-0 z-40 px-3 md:hidden [body[data-comment-typing]_&]:hidden ${navHidden
            ? "bottom-[calc(0.75rem+env(safe-area-inset-bottom))]"
            : "bottom-[calc(4rem+env(safe-area-inset-bottom))]"}`}
        >
          <div className="mx-auto flex max-w-md items-center gap-3 rounded-2xl border border-white/25 glass bg-slate-900/80 p-3 shadow-lg backdrop-blur-xl">
            <AppIconMark className="size-10" />
            <p className="min-w-0 flex-1 text-xs leading-snug text-slate-100">{L("ホーム画面に追加すると、アプリのようにすぐ開けます")}</p>
            <Button type="button" onClick={() => setOpen(true)} className="min-h-9 shrink-0 px-3.5 text-xs">{L("追加方法")}</Button>
            <button
              type="button"
              onClick={close}
              aria-label={L("閉じる")}
              className="flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-full text-slate-300 hover:bg-white/16 hover:text-white"
            >
              <X className="size-4" aria-hidden />
            </button>
          </div>
        </div>
      ) : null}

      {open ? (
        <div className="fixed inset-0 z-50 flex items-end justify-center sm:items-center" role="dialog" aria-modal="true" aria-labelledby="install-guide-title">
          <button type="button" aria-label={L("閉じる")} onClick={close} className="absolute inset-0 cursor-default bg-black/60" />
          <div
            className="relative max-h-[90dvh] w-full max-w-md overflow-y-auto rounded-t-3xl border border-white/20 bg-slate-900 p-5 shadow-2xl sm:rounded-3xl"
            style={{ paddingBottom: "calc(1.25rem + env(safe-area-inset-bottom))" }}
          >
            <div className="flex items-start justify-between gap-3">
              <div>
                <h2 id="install-guide-title" className="text-lg font-semibold text-white">{L("ホーム画面に追加して使う")}</h2>
                <p className="mt-1 text-xs text-slate-300">{L("アプリのようにワンタップで開けます。無料で、数十秒で終わります。")}</p>
              </div>
              <button
                type="button"
                onClick={close}
                aria-label={L("閉じる")}
                className="flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-full text-slate-300 hover:bg-white/16 hover:text-white"
              >
                <X className="size-5" aria-hidden />
              </button>
            </div>

            {platform === "other" ? (
              <p className="mt-5 rounded-xl border border-white/15 bg-white/8 p-4 text-sm text-slate-200">{L("スマホのブラウザ(iPhone は Safari、Android は Chrome)でこのページを開くと、ホーム画面に追加できます。")}</p>
            ) : (
              <>
                {platform === "android" && prompt ? (
                  <Button type="button" onClick={install} className="mt-4 w-full gap-2 py-3">
                    <Download className="size-4" aria-hidden />{L("このままアプリとして追加する")}</Button>
                ) : null}
                <InstallStepList steps={steps} />
              </>
            )}

            <Button type="button" variant="secondary" onClick={close} className="mt-6 w-full py-3">{L("あとで")}</Button>
          </div>
        </div>
      ) : null}
    </>
  );
}

function InstallStepList({ steps }: { steps: Step[] }) {
  return (
    <ol className="mt-5 space-y-5">
      {steps.map((step, index) => (
        <li key={step.title}>
          <div className="mb-2 flex items-start gap-2.5">
            <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-blue-600 text-xs font-bold text-pure-white">
              {index + 1}
            </span>
            <div>
              <p className="text-sm font-semibold text-white">{step.title}</p>
              <p className="mt-0.5 text-xs text-slate-300">{step.body}</p>
            </div>
          </div>
          {step.art}
        </li>
      ))}
    </ol>
  );
}

const subscribeInstallPage = () => () => {};

export function InstallInstructions() {
  const platform = useSyncExternalStore(subscribeInstallPage,
    () => isStandalone() ? "installed" : detectInstallPlatform(navigator.userAgent, navigator.maxTouchPoints),
    () => null);
  if (!platform) return <p className="text-sm text-slate-300">{L("追加方法を読み込んでいます…")}</p>;
  if (platform === "installed") return <p className="text-sm text-slate-200">{L("ホーム画面に追加済みです。次回もホーム画面のアイコンから開けます。")}</p>;
  if (platform === "other") return <p className="text-sm text-slate-200">{L("スマホのブラウザ(iPhone は Safari、Android は Chrome)でこのページを開くと、ホーム画面に追加できます。")}</p>;
  return <InstallStepList steps={stepsFor(platform)} />;
}
