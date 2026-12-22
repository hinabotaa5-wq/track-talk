import { currentLocale, L } from "@/lib/i18n";
import type { PremiumKind, ReviewRequest } from "./types";

// プレミアム（本体 #1053、#2285 で動画単位）。新規申込みは動画1〜5本で、動画ごとに選手の記入欄と
// コーチの回答欄を持つ。テーマ／グループとまとめは新規では使わず、既存の旧依頼の表示だけに残す。
// 本数・入力の上限は API（apps/api/internal/httpx/premium.go）と揃える。

// 旧依頼の表示にだけ使うテーマのテンプレ。内部値は既存データと DB の CHECK 制約に合わせる。
export const premiumKinds: PremiumKind[] = ["race", "start", "second_half", "practice"];

export const premiumKindLabels: Record<PremiumKind, string> = {
  get race() { return L("レース"); },
  get start() { return L("スタート"); },
  get second_half() { return L("後半"); },
  get practice() { return L("トレーニング"); },
  get other() { return L("その他"); },
};

export const maxPremiumVideos = 5;
// 旧依頼の表示互換のために残す（新規申込みではグループを作らない）。
export const maxPremiumGroups = 5;
// 返却の動画ごと（旧依頼ではグループごと）の記入と、旧依頼のまとめの上限。
export const maxPremiumSectionChars = 2000;
export const maxPremiumSummaryChars = 2000;
// 選手の記入欄は動画ごとに500文字まで（本体 #2285）。超過は切り捨てず、その場で警告する。
export const maxPremiumVideoNoteChars = 500;
// 旧依頼の入力上限の記録。新規申込みでは使わない。
export const premiumGroupInputLimits = { title: 30, focus_note: 300 } as const;
export const premiumVideoInputLimits = { race_time: 100, wind_speed: 50 } as const;

// defaultGroupTitle は旧依頼の表示互換のために残す。新規申込みでは使わない。
export function defaultGroupTitle(kind: PremiumKind, taken: string[]): string {
  const base = premiumKindLabels[kind];
  if (!taken.includes(base)) return base;
  for (let n = 2; ; n++) {
    // 英語表示は「Race 2」のように間を空ける（本番点検 12/22：「Race1」と詰まって見えた）。
    const title = currentLocale() === "en" ? `${base} ${n}` : `${base}${n}`;
    if (!taken.includes(title)) return title;
  }
}

export function isPremium(request: Pick<ReviewRequest, "plan">): boolean {
  return request.plan === "premium";
}

// プレミアムの申込画面への道。コーチ一覧のプレミアムタブ・特集ページから使う。
export function premiumRequestHref(coachID: string): string {
  return `/coaching/new?plan=premium&coach=${encodeURIComponent(coachID)}&pay=card`;
}

// premium_format が無い古い応答は、回答の最低文字数の版で判定する（版2以上が動画単位）。
export function isPremiumVideoFormat(request: Pick<ReviewRequest, "premium_format" | "answer_min_length_version">): boolean {
  if (request.premium_format) return request.premium_format === "video";
  return (request.answer_min_length_version ?? 0) >= 2;
}
