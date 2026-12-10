// コーチのログインの確認コード（メール、本体 #1505）まわりの判定。画面から切り離してテストする。
// API は、承認済みのコーチ（管理者を除く）が確認コードを入れるまで、ログインが要る操作を 403 coach_email_verification_required で断る。
// 画面は /v1/me の coach_email_verification_required を見て、確認コードの入力画面を出す。
import { isAccountGateOpenPath, normalizeTotpCode } from "@/lib/account-security";

export type CoachEmailGateState = "none" | "verify";

// いまの画面で、確認コードの入力画面を出すか。
// - プロフィールがまだ無い（読み込み中）間は決めつけずに出さない（その間も API が守る）。
// - ログイン・登録・規約・お問い合わせの画面は止めない（メールが届かない人の連絡先になる）。
export function coachEmailGateState(input: {
  pathname: string;
  verificationRequired?: boolean | null;
}): CoachEmailGateState {
  if (isAccountGateOpenPath(input.pathname)) return "none";
  return input.verificationRequired === true ? "verify" : "none";
}

// 入力は認証アプリのコードと同じ規則で整える（全角数字→半角、空白とハイフンを除く）。API も同じ規則で整える。
export function normalizeCoachEmailCode(raw: string): string {
  return normalizeTotpCode(raw);
}

export function isCoachEmailCode(raw: string): boolean {
  return /^\d{6}$/.test(normalizeCoachEmailCode(raw));
}
