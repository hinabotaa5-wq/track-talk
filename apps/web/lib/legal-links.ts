import { currentLocale, type Locale } from "./i18n";

// 規約・プライバシーのリンク先（英語化 R-01）。
// 英語表示では米国向け英語文書（正式版）へ誘導し、日本語文書を見せない。
// コミュニティガイドラインは英語版が無いため、英語表示ではリンク自体を出さない
// （US 同意対象から外す仮置き。運営者判断が変わればここを差し替える）。
export function termsHref(locale: Locale = currentLocale()): string {
  return locale === "en" ? "/legal/us-terms" : "/terms";
}

export function privacyHref(locale: Locale = currentLocale()): string {
  return locale === "en" ? "/legal/us-privacy" : "/privacy";
}

export function guidelinesHref(locale: Locale = currentLocale()): string | null {
  return locale === "en" ? null : "/guidelines";
}
