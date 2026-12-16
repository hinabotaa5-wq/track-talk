import { currentLocale, type Locale } from "./i18n";

// 規約・プライバシーのリンク先（英語化 R-01、2026-12-16 残件修正）。
// 居住国が分かっている画面では居住地基準で切り替える：米国居住者は表示言語に
// かかわらず米国向け英語文書（正式版）へ、日本居住者など米国以外は表示言語に
// かかわらず同意対象の日本語文書へ誘導する。日本語文書は ?document=ja で
// 明示的に開く形にし、英語表示でもゲートで差し替わらずに読める。
// 居住国が分からない公開画面だけ、表示言語を手がかりにする。
// コミュニティガイドラインは全文英訳があり英語表示でも読めるが、US 同意対象
// には含めない法務判断（理由は guidelines ページと document-consent の注記）。
export const japaneseTermsHref = "/terms?document=ja";
export const japanesePrivacyHref = "/privacy?document=ja";
export const japanesePrivacyArticle7Href = "/privacy?document=ja#article-7";

export function termsHref(locale: Locale = currentLocale()): string {
  return locale === "en" ? "/legal/us-terms" : "/terms";
}

export function privacyHref(locale: Locale = currentLocale()): string {
  return locale === "en" ? "/legal/us-privacy" : "/privacy";
}

export function guidelinesHref(locale: Locale = currentLocale()): string {
  void locale;
  return "/guidelines";
}

// 申告居住国（country）が分かっている画面用。未申告（空文字）は表示言語基準。
export function termsHrefForResidence(country: string, locale: Locale = currentLocale()): string {
  if (country === "US") return "/legal/us-terms";
  if (country) return japaneseTermsHref;
  return termsHref(locale);
}

export function privacyHrefForResidence(country: string, locale: Locale = currentLocale()): string {
  if (country === "US") return "/legal/us-privacy";
  if (country) return japanesePrivacyHref;
  return privacyHref(locale);
}
