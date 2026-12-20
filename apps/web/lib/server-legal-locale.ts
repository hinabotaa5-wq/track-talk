import type { Locale } from "./i18n";
import { platformMeasuresEnabled } from "./features";

// 日本語文書ページのサーバー側判定（2026-12-16 英語化残件修正）。
// 従来は日本語本文が SSR 初期 HTML に入り、英語表示ではクライアント側の
// ゲートで差し替えるだけだったため、検索流入・no-JS・辞書読込失敗で
// 米国ユーザーに日本語規約が届いた。英語 URL の分離（/en/... の新設と
// 全リンク・canonical・sitemap の作り替え）より小さい、proxy での
// Accept-Language 判定＋案内ページへの rewrite を採る。日本語ページ自体は
// 静的のまま保てる。判定は表示言語の決め方（detectBrowserLocale）と
// 同じく en で始まる希望言語だけ英語とし、それ以外は日本語。
export function localeFromAcceptLanguage(value: string | null): Locale {
  if (!value) return "ja";
  for (const part of value.split(",")) {
    const lang = part.split(";")[0]?.trim().toLowerCase() ?? "";
    if (lang.startsWith("en")) return "en";
    if (lang.startsWith("ja")) return "ja";
    // ja / en 以外（es-US 等）は飛ばし、次の希望言語を見る。
  }
  return "ja";
}

// 日本語文書のパス。英語の希望言語で来たら案内ページへ rewrite する。
export const japaneseLegalPaths = ["/terms", "/privacy", "/legal/commerce", "/legal/platform"] as const;

export function isJapaneseLegalPath(pathname: string): boolean {
  return (japaneseLegalPaths as readonly string[]).includes(pathname);
}

// ?document=ja は「日本居住者向けの日本語文書を読む」という明示の選択
// （同意画面・居住地変更・保護者ページからのリンク）なので本文を出す。
export function shouldShowJapaneseLegalGuidance(
  pathname: string,
  documentParam: string | null,
  acceptLanguage: string | null,
  platformAvailable: boolean = platformMeasuresEnabled,
): boolean {
  if (!isJapaneseLegalPath(pathname)) return false;
  // /legal/platform は継続プラン未提供の間は本文自体が404。英語案内へ
  // rewriteすると、案内の日本語文書リンクが404への死にリンクになる。
  if (pathname === "/legal/platform" && !platformAvailable) return false;
  if (documentParam === "ja") return false;
  return localeFromAcceptLanguage(acceptLanguage) === "en";
}
