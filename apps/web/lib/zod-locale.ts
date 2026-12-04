import type { Locale } from "./i18n";

// zod の既定の文言を表示言語に合わせるための受け渡し口（本体 #530、#1165）。
// zod は入力欄の検証がある画面でだけ使う大きなライブラリなので、全画面に置く LocaleProvider からは
// zod 本体を読み込まない。言語はここに覚えておき、lib/validators.ts が読み込まれた時点と、
// その後の切り替えのたびに当てる。
let current: Locale = "ja";
let apply: ((locale: Locale) => void) | null = null;

export function setZodLocale(locale: Locale) {
  current = locale;
  apply?.(locale);
}

// lib/validators.ts が読み込まれたときに呼ぶ。いまの言語をすぐに当てる。
export function registerZodLocale(applier: (locale: Locale) => void) {
  apply = applier;
  applier(current);
}
