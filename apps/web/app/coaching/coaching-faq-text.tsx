"use client";

import { L } from "@/lib/i18n";

// 初期HTMLにも文言を描き、ブラウザ言語による LocaleProvider の再描画で英訳する。
// FAQ の見出し構造・配列・JSON-LD はサーバー側に置く。
export function CoachingFaqText({ text }: { text: string }) {
  return L(text);
}
