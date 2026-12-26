"use client";

import { useEffect, useState } from "react";
import { usePathname } from "next/navigation";
import { isEnglishCoachingLanding, isPrivilegedPath, umamiBeforeSendName } from "@/lib/analytics";

export const umamiScriptId = "umami-script";
export const umamiScriptSrc = "https://cloud.umami.is/script.js";

// 第三者の計測スクリプト（Umami）を一般画面にだけ読み込む（#2189）。
// 管理画面（/admin）・コーチ画面（/coach）では読み込まない。一般画面で読み込んだ後に
// 画面内の遷移で権限のある画面へ来たときは、読み込み済みのスクリプトをメモリから外すため文書ごと読み直す
// （読み直した文書は proxy が計測を許可しない CSP を返し、ここでも読み込まない）。
// 読み込みは従来の next/script の lazyOnload と同じく、ページの load 後の空き時間に行う。
// 英語トップは /en/coaching と同じ画面。広告UTM例外のある /coaching と区別する。
function skipScript(path: string) {
  return isPrivilegedPath(path) || isEnglishCoachingLanding(path);
}

export function UmamiScript() {
  const pathname = usePathname() ?? "/";
  const excluded = skipScript(pathname);
  // 文書を読み込んだときの画面が権限のある画面だったか（本体 #2420）。この部品はルートのレイアウトにあり文書ごとに1回だけ作られるので、
  // 最初の描画の経路が文書の経路になる。権限のある画面の文書は proxy が計測を許可しない CSP を返しているため、
  // 未ログインで /coach・/admin から画面内の移動で /login へ来たときなど、文書を読み直すまでは一般画面でも読み込まない
  // （読み込むと CSP 違反でブロックされ、コンソールにエラーが出るだけになる）。
  const [documentPrivileged] = useState(() => typeof window !== "undefined" && isPrivilegedPath(window.location.pathname));

  useEffect(() => {
    if (excluded) {
      if (document.getElementById(umamiScriptId)) window.location.reload();
      return;
    }
    if (documentPrivileged) return;
    if (document.getElementById(umamiScriptId)) return;
    let cancelled = false;
    const load = () => {
      // 待っている間に権限のある画面へ移っていたら読み込まない。
      if (cancelled || skipScript(window.location.pathname) || document.getElementById(umamiScriptId)) return;
      const script = document.createElement("script");
      script.id = umamiScriptId;
      script.src = umamiScriptSrc;
      script.defer = true;
      script.dataset.websiteId = "0442ad3b-c5a2-45d8-825e-09bb48eded74";
      script.dataset.beforeSend = umamiBeforeSendName;
      script.dataset.domains = "track-talk.netlify.app";
      document.body.appendChild(script);
    };
    const idle = () => {
      if ("requestIdleCallback" in window) window.requestIdleCallback(load);
      else setTimeout(load, 1);
    };
    if (document.readyState === "complete") idle();
    else window.addEventListener("load", idle, { once: true });
    return () => {
      cancelled = true;
      window.removeEventListener("load", idle);
    };
  }, [excluded, documentPrivileged]);

  return null;
}
