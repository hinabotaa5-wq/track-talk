import { reviewEvents } from "@/lib/review";
import { reviewAthleteInfoKeys, type ReviewAthleteInfo, type ReviewAthleteInfoKey } from "@/lib/purchase-confirm";
import type { CoachEvent } from "@/lib/types";

// スタンダード申込フォームの下書き（本体 #1182）。未ログインで入力した内容をこの端末（localStorage）にだけ残し、
// ログインして戻ってきたときに続きから入力できるようにする。サーバーには送らない。
// 動画はファイル本体を残せないので、再選択の案内に使うファイル名だけを持つ。
// 未成年の宣言（チェック・表示や操作の時刻）は、購入のたびに本人が改めて行うものなので持たない。
// キーは個人情報系として、ログアウト・退会で消す（lib/sign-out.ts の clearPersonalStorage）。

export const reviewRequestDraftKeyPrefix = "review-request-draft:";
export const reviewRequestDraftKey = `${reviewRequestDraftKeyPrefix}v1`;
// 保存から24時間を過ぎた下書きは復元しない。
export const reviewRequestDraftMaxAgeMs = 24 * 60 * 60 * 1000;

const questionMax = 1000;
const subjectDescriptionMax = 100;
// 選手情報の上限はフォーム・サーバーと同じ。
const athleteInfoMax: Record<ReviewAthleteInfoKey, number> = { focus_note: 300, pb: 100, goal_time: 100, wind_speed: 50, body_condition: 300 };
const coachIDMax = 100;
const videoNameMax = 255;

export type ReviewDraftMethod = "card" | "tickets" | "coupon";

export type ReviewRequestDraft = {
  event: CoachEvent;
  coachID: string;
  question: string;
  subjectDescription: string;
  athleteInfo: ReviewAthleteInfo;
  method: ReviewDraftMethod;
  videoName: string | null;
};

type StoredDraft = {
  saved_at: number;
  event: string;
  coach_id: string;
  question: string;
  subject_description: string;
  athlete_info: Partial<Record<ReviewAthleteInfoKey, string>>;
  method: string;
  video_name: string | null;
};

// 何も入力していない下書きは残さない。種目とコーチは URL の指定やコーチの担当種目で自動で決まることがあるので、
// それだけでは入力に数えない（開いただけで「動画を選び直して」の案内が出ないように）。
export function isEmptyReviewDraft(draft: ReviewRequestDraft): boolean {
  return !draft.question
    && !draft.subjectDescription
    && reviewAthleteInfoKeys.every((key) => !draft.athleteInfo[key])
    && draft.method === "card"
    && !draft.videoName;
}

export function serializeReviewDraft(draft: ReviewRequestDraft, now: number): string {
  const stored: StoredDraft = {
    saved_at: now,
    event: draft.event,
    coach_id: draft.coachID,
    question: draft.question,
    subject_description: draft.subjectDescription,
    athlete_info: Object.fromEntries(reviewAthleteInfoKeys.filter((key) => draft.athleteInfo[key]).map((key) => [key, draft.athleteInfo[key]!])),
    method: draft.method,
    video_name: draft.videoName,
  };
  return JSON.stringify(stored);
}

const text = (value: unknown, max: number): string => (typeof value === "string" ? value.slice(0, max) : "");

// 壊れた JSON・期限切れ・型の合わない下書きは null（通常の表示に戻る）。各欄は今の上限で丸める。
export function parseReviewDraft(raw: string | null, now: number): ReviewRequestDraft | null {
  if (!raw) return null;
  let data: unknown;
  try {
    data = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) return null;
  const stored = data as Partial<StoredDraft>;
  if (typeof stored.saved_at !== "number" || !Number.isFinite(stored.saved_at)) return null;
  if (stored.saved_at > now || now - stored.saved_at > reviewRequestDraftMaxAgeMs) return null;
  if (!reviewEvents.includes(stored.event as CoachEvent)) return null;
  const method: ReviewDraftMethod = stored.method === "tickets" || stored.method === "coupon" ? stored.method : "card";
  const info = stored.athlete_info && typeof stored.athlete_info === "object" && !Array.isArray(stored.athlete_info) ? stored.athlete_info : {};
  const athleteInfo: ReviewAthleteInfo = {};
  for (const key of reviewAthleteInfoKeys) {
    const value = text((info as Record<string, unknown>)[key], athleteInfoMax[key]);
    if (value) athleteInfo[key] = value;
  }
  const videoName = text(stored.video_name, videoNameMax);
  return {
    event: stored.event as CoachEvent,
    coachID: text(stored.coach_id, coachIDMax).trim(),
    question: text(stored.question, questionMax),
    subjectDescription: text(stored.subject_description, subjectDescriptionMax),
    athleteInfo,
    method,
    videoName: videoName || null,
  };
}

// 端末の保存先を使えない（プライベートモード・容量超過など）ときは、下書きなしで続ける。
function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function loadReviewDraft(now = Date.now()): ReviewRequestDraft | null {
  try {
    return parseReviewDraft(storage()?.getItem(reviewRequestDraftKey) ?? null, now);
  } catch {
    return null;
  }
}

export function saveReviewDraft(draft: ReviewRequestDraft, now = Date.now()) {
  try {
    if (isEmptyReviewDraft(draft)) storage()?.removeItem(reviewRequestDraftKey);
    else storage()?.setItem(reviewRequestDraftKey, serializeReviewDraft(draft, now));
  } catch {
    // 保存できなくても入力は続けられる。
  }
}

export function clearReviewDraft() {
  try {
    storage()?.removeItem(reviewRequestDraftKey);
  } catch {
    // 消せなくても申込みは済んでいる。24時間で復元されなくなる。
  }
}
