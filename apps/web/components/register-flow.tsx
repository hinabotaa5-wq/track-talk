"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

// 新規登録画面から開いたページでは、ページの種類を問わず下のメニューを出さない
// （#2551 修正6、運営者指示 2026-12-27）。遷移先ページ内のリンクをさらに辿った
// 場合も維持するため、新規登録画面と ?from=register のページでは、内部リンクの
// 遷移先へ from=register を引き継ぐ。タブの本体画面へ出るリンクは流れの終了
// として引き継がず、下のメニューを戻す。外部サイト・mailto・別タブは対象外。
const tabRootPaths = new Set(["/", "/coaching", "/memo", "/competitions"]);

export function isRegisterFlow(pathname: string, search: string) {
  return pathname === "/register" || new URLSearchParams(search).get("from") === "register";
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
  if (tabRootPaths.has(url.pathname)) return null;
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
      event.stopPropagation();
      router.push(href);
    }
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, [router]);
  return null;
}
