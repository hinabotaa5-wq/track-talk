// 入力欄の文字数上限（本体 #2289）。上限は入力中に見せ、黙って切らない（maxLength は使わない）。
// 文字数は API（Go の utf8.RuneCountInString）と同じくコードポイントで数える。
// String.length は絵文字などのサロゲートペアを2と数えるため、API の判定とずれる。

import { currentLocale } from "@/lib/i18n";

export function charCount(s: string): number {
  return Array.from(s).length;
}

// 上限に近づいたら警告色にする割合。
export const charLimitWarnRatio = 0.9;

export type CharLimitLevel = "ok" | "near" | "over";

export function charLimitLevel(count: number, max: number): CharLimitLevel {
  if (count > max) return "over";
  if (count >= Math.ceil(max * charLimitWarnRatio)) return "near";
  return "ok";
}

export function isOverCharLimit(s: string, max: number, opts: { trim?: boolean } = {}): boolean {
  return charCount(opts.trim ? s.trim() : s) > max;
}

// 表示用の数。英語表示は3桁区切り（1,000）、日本語表示は区切らない（1000）。
export function formatCount(n: number): string {
  return currentLocale() === "en" ? n.toLocaleString("en-US") : String(n);
}
