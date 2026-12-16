"use client";

import { usePathname } from "next/navigation";
import { useSyncExternalStore, type ReactNode } from "react";
import { JapaneseLegalGuidance } from "@/components/japanese-legal-guidance";
import { detectBrowserLocale } from "@/lib/i18n";

function subscribeBrowserLanguage(onChange: () => void) {
  window.addEventListener("languagechange", onChange);
  return () => {
    window.removeEventListener("languagechange", onChange);
  };
}

// 日本語文書（利用規約・プライバシーポリシー・特商法表記・プラットフォーム措置）の
// 英語表示時の出し方。サーバー側判定（lib/server-legal-locale）が本線で、ここは
// 二重の防壁：英語辞書の読込失敗で表示言語が日本語のままになっても、ブラウザ
// 言語が英語なら日本語本文を出さない（fail-closed）。?document=ja は日本居住者
// 向け日本語文書を読む明示の選択なので本文を出す。
export function JapaneseLegalGate({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const wanted = useSyncExternalStore(subscribeBrowserLanguage, detectBrowserLocale, () => "ja" as const);
  const explicitJapanese =
    typeof window !== "undefined" &&
    new URLSearchParams(window.location.search).get("document") === "ja";
  if (wanted !== "en" || explicitJapanese) return <>{children}</>;
  return <JapaneseLegalGuidance japaneseHref={`${pathname}?document=ja`} />;
}
