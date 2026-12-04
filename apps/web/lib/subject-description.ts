import { L } from "@/lib/i18n";
import { looksLikeContact } from "@/lib/solicitation";

// 申込の必須欄「動画の中でどの選手か」（本体 #1175）。スタンダードは依頼全体で1つ、プレミアムは動画1本ごと。
// 上限・数え方はサーバー（apps/api/internal/httpx/review.go の requiredSubjectDescription）と同じ。
export const maxSubjectDescriptionChars = 100;

export function subjectDescriptionLabel(): string {
  return L("動画の中でどの選手か");
}

// 一人だけ映っている動画のためのチップで入る文。
export function subjectDescriptionSoloText(): string {
  return L("私だけが映っています");
}

export function subjectDescriptionHelp(): string {
  return L("例：レース「3レーン、青いユニフォーム」／練習「画面の手前、黒いスパイク」");
}

export function subjectDescriptionPlaceholder(): string {
  return L("例：3レーン、青いユニフォーム");
}

// 空白と記号を除いた文字数（サーバーの meaningfulRunes、review-info-request.tsx の meaningfulLength と同じ数え方）。
export function meaningfulLength(s: string): number {
  return (s.match(/[\p{L}\p{N}]/gu) ?? []).length;
}

// 入力の誤り。required＝未入力・空白だけ・記号だけ、contact＝連絡先らしき文字列。問題がなければ null。
// 上限は入力欄の maxLength で止める。
export type SubjectDescriptionError = "required" | "contact" | null;

export function subjectDescriptionError(value: string | null | undefined): SubjectDescriptionError {
  const v = (value ?? "").trim();
  if (meaningfulLength(v) === 0) return "required";
  if (looksLikeContact(v)) return "contact";
  return null;
}

export function subjectDescriptionErrorText(error: Exclude<SubjectDescriptionError, null>): string {
  return error === "required"
    ? L("動画の中でどの選手かを記入してください")
    : L("外部の連絡先（URL・メール・SNS IDなど）は送れません。");
}

// プレミアムで動画を追加したときの初期値（本体 #1175 補足1）。その時点でフォーム内にある動画のうち、
// 並び順で最後にある入力済みの値を引き継ぐ（グループを跨ぐ）。入力済みの動画が無ければ空。
// 引き継いだ値は通常の入力値として扱い、後から前の動画を直しても連動しない（追加の時点で1回だけ決める）。
export function inheritedSubjectDescription(videosInOrder: readonly { subject_description: string }[]): string {
  for (let i = videosInOrder.length - 1; i >= 0; i--) {
    if (videosInOrder[i].subject_description.trim()) return videosInOrder[i].subject_description;
  }
  return "";
}
