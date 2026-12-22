"use client";
import { detectBrowserLocale, L } from "@/lib/i18n";

import { useCallback, useEffect, useRef, useState } from "react";

// 登録・ログイン・パスワード再設定の自動操作対策(Cloudflare Turnstile)。
// サイトキーが無い間は何も出さず、トークンも送らない。Supabase 側で CAPTCHA を有効にするときに、
// NEXT_PUBLIC_TURNSTILE_SITE_KEY を入れて画面を出してから、Supabase の設定を切り替える。
const captchaSiteKey = process.env.NEXT_PUBLIC_TURNSTILE_SITE_KEY ?? "";

type Turnstile = {
  render: (el: HTMLElement, options: Record<string, unknown>) => string;
  reset: (id: string) => void;
  remove: (id: string) => void;
};

declare global {
  interface Window {
    turnstile?: Turnstile;
  }
}

const scriptURL = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
let scriptPromise: Promise<Turnstile> | null = null;

function loadTurnstile(): Promise<Turnstile> {
  if (window.turnstile) return Promise.resolve(window.turnstile);
  scriptPromise ??= new Promise<Turnstile>((resolve, reject) => {
    const script = document.createElement("script");
    script.src = scriptURL;
    script.async = true;
    script.onload = () => (window.turnstile ? resolve(window.turnstile) : reject(new Error("turnstile")));
    script.onerror = () => {
      scriptPromise = null;
      reject(new Error("turnstile"));
    };
    document.head.appendChild(script);
  });
  return scriptPromise;
}

// フォームで使う。required が false のとき(サイトキー無し)は token を待たない。
// トークンは1回しか使えないので、送ったあとは成否にかかわらず reset() して取り直す。
export function useCaptcha() {
  const [token, setToken] = useState("");
  const [resetKey, setResetKey] = useState(0);
  const reset = useCallback(() => {
    setToken("");
    setResetKey((n) => n + 1);
  }, []);
  const required = captchaSiteKey !== "";
  return {
    required,
    token,
    ready: !required || token !== "",
    // Supabase に渡す値。サイトキーが無い間は送らない。
    captchaToken: required && token ? token : undefined,
    reset,
    widget: required ? <AuthCaptcha onToken={setToken} resetKey={resetKey} /> : null,
  };
}

function AuthCaptcha({ onToken, resetKey }: { onToken: (token: string) => void; resetKey: number }) {
  const ref = useRef<HTMLDivElement>(null);
  const widgetId = useRef<string | null>(null);
  const tokenRef = useRef(onToken);
  const [failed, setFailed] = useState(false);
  // 期限切れ・失敗で送信ボタンが無言で押せなくならないよう、理由を文面で出す。
  const [notice, setNotice] = useState<"expired" | "error" | "">("");

  useEffect(() => {
    tokenRef.current = onToken;
  }, [onToken]);

  function resetWidget() {
    if (widgetId.current) window.turnstile?.reset(widgetId.current);
  }

  useEffect(() => {
    let active = true;
    loadTurnstile()
      .then((turnstile) => {
        if (!active || !ref.current || widgetId.current) return;
        widgetId.current = turnstile.render(ref.current, {
          sitekey: captchaSiteKey,
          // 固定幅（300px）だと狭い画面・狭いフォームで「Verify you are human」が切れる。
          // flexible でコンテナ幅に追随させる（下のラッパー側の幅指定と対）。
          size: "flexible",
          language: detectBrowserLocale() === "en" ? "en" : "ja",
          theme: "dark",
          callback: (token: string) => {
            setNotice("");
            tokenRef.current(token);
          },
          // 期限切れ・時間切れは、文面を出して確認を取り直す（reset）。
          "expired-callback": () => {
            tokenRef.current("");
            setNotice("expired");
            resetWidget();
          },
          "timeout-callback": () => {
            tokenRef.current("");
            setNotice("expired");
            resetWidget();
          },
          // 失敗は自動で繰り返さず、文面と「もう一度確認する」で取り直せるようにする。
          "error-callback": () => {
            tokenRef.current("");
            setNotice("error");
          },
        });
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
      if (widgetId.current) window.turnstile?.remove(widgetId.current);
      widgetId.current = null;
    };
  }, []);

  useEffect(() => {
    if (resetKey > 0 && widgetId.current) window.turnstile?.reset(widgetId.current);
  }, [resetKey]);

  return (
    <div className="w-full min-w-0 space-y-1">
      {/* flexible ウィジェットがコンテナ幅に収まるよう、幅の上限と iframe の追随を明示する。 */}
      <div ref={ref} className="min-h-[65px] w-full max-w-full [&>iframe]:block [&>iframe]:w-full [&>iframe]:max-w-full" />
      {failed ? <p className="text-sm text-red-400">{L("確認の読み込みに失敗しました。ページを読み直してください。")}</p> : null}
      {notice === "expired" ? (
        <p className="text-sm text-red-400">{L("「人間であることの確認」の有効期限が切れました。もう一度確認してください。確認が終わるまで送信できません。")}</p>
      ) : null}
      {notice === "error" ? (
        <div className="space-y-1">
          <p className="text-sm text-red-400">{L("「人間であることの確認」に失敗しました。もう一度確認してください。確認が終わるまで送信できません。")}</p>
          <button
            type="button"
            className="text-sm text-blue-400 underline transition active:scale-[0.98]"
            onClick={() => {
              setNotice("");
              resetWidget();
            }}
          >
            {L("もう一度確認する")}
          </button>
        </div>
      ) : null}
    </div>
  );
}
