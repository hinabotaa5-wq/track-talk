"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

// 登録時の同意文書と、そこから辿れる法定表示・コーチ向け規約に限定する。
const legalPaths = new Set([
  "/terms", "/guidelines", "/privacy",
  "/legal/us-terms", "/legal/us-privacy", "/legal/consumer-health-data-privacy",
  "/legal/commerce", "/legal/coach-terms", "/legal/coach-addendum", "/legal/coach-privacy",
]);

// 最初の描画前に html へ印を付ける起動スクリプト（layout の head で実行）。
// 静的 HTML では下部メニューが入っているため、登録フローでは CSS で最初から
// 隠し、JS 実行後に消える一瞬の表示をなくす（#2557）。対象パスは legalPaths
// から生成し、二重管理しない。印の付け外しは BottomNav が遷移のたびに同期する。
export const registerFlowStartupScript =
  `(function(){try{var p=${JSON.stringify([...legalPaths, "/login"])};` +
  `if(p.indexOf(location.pathname)>=0&&new URLSearchParams(location.search).get("from")==="register")` +
  `{document.documentElement.dataset.registerFlow="1"}}catch(e){}})();`;

export function isRegisterFlow(pathname: string, search: string) {
  // 登録からログインへの直リンクには明示的に from=register が付いている。
  return pathname === "/register" ||
    ((legalPaths.has(pathname) || pathname === "/login") && new URLSearchParams(search).get("from") === "register");
}

// 引き継ぎ後の href。対象外なら null。
export function registerFlowHref(pathname: string, search: string, href: string, origin: string) {
  if (!isRegisterFlow(pathname, search)) return null;
  let url: URL;
  try {
    url = new URL(href, origin);
  } catch {
    return null;
  }
  if (url.origin !== origin) return null;
  if (!legalPaths.has(url.pathname)) return null;
  // 同じページ内のアンカー移動は遷移ではない。
  if (url.pathname === pathname && url.search === search) return null;
  if (url.searchParams.get("from") === "register") return null;
  url.searchParams.set("from", "register");
  return `${url.pathname}${url.search}${url.hash}`;
}

export function RegisterFlowLinks() {
  const router = useRouter();
  useEffect(() => {
    function onClick(event: MouseEvent) {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>("a[href]") : null;
      if (!link || link.target === "_blank" || link.hasAttribute("download")) return;
      const href = registerFlowHref(window.location.pathname, window.location.search, link.getAttribute("href") ?? "", window.location.origin);
      if (!href) return;
      event.preventDefault();
      // Next Link は defaultPrevented を見て二重遷移を避ける。リンク自身の onClick には伝播させる。
      router.push(href);
    }
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, [router]);
  return null;
}
