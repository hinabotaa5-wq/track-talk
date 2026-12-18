import { L } from "./i18n";
import type { TranslationState, WorkOrder, WorkOrderTerms } from "@/lib/types";
export type Consultation = {
  id: string; request_key: string; status: "draft" | "awaiting_payment" | "offered" | "in_review" | "answered" | "declined" | "expired" | "cancelled";
  funding: "ticket" | "cash"; price_yen: number; payment_state: "unpaid" | "paid" | "refund_pending" | "partially_refunded" | "refunded"; refunded_yen?: number;
  minor: boolean;
  // 支払う人。18歳未満のパーソナル指導の相談は保護者、それ以外（18歳未満の添削のあとの相談を含む）は本人。
  payer: "requester" | "guardian";
  question: string; answer: string; video_public_id: string | null; video_url: string | null; answer_video_url: string | null;
  clarify_body: string | null; clarification: string | null; clarify_requested_at: string | null; clarified_at: string | null;
  // 言語の異なるコーチとのやり取りの訳（本体 #916・#1912）。選手の質問・確認とコーチの回答・補足を両方向に訳す。対象外・訳が無い・古いときは null。
  question_en?: string | null; question_ja?: string | null; answer_ja?: string | null; answer_en?: string | null;
  clarify_body_en?: string | null; clarify_body_ja?: string | null; clarification_ja?: string | null; clarification_en?: string | null;
  question_en_translation_state?: TranslationState; question_ja_translation_state?: TranslationState;
  answer_ja_translation_state?: TranslationState; answer_en_translation_state?: TranslationState;
  clarify_body_en_translation_state?: TranslationState; clarify_body_ja_translation_state?: TranslationState;
  clarification_ja_translation_state?: TranslationState; clarification_en_translation_state?: TranslationState;
  answered_at: string | null; respond_by: string | null; answer_by: string | null; expires_at: string; created_at: string; purged: boolean; hidden: boolean;
  // 相談に添付された動画ファイルの削除が完了した。
  videos_purged?: boolean;
  // フォーム添削の追加質問で、コーチにだけ付く取引条件。引き受ける前は terms、引き受けた後は work_order。
  terms?: WorkOrderTerms; work_order?: WorkOrder;
};
export type ConsultationRoom = {
  consultations: Consultation[]; role: "requester" | "coach" | "guardian"; funding: "ticket" | "cash";
  price_yen: number; can_purchase: boolean; block_reason: string; requires_video: boolean; sales_ended?: boolean;
  // 依頼した本人が18歳未満か（購入のたびの宣言を出すかどうか）。
  minor?: boolean;
  // 担当コーチの表示名と所在国（本体 #1557。海外コーチの特定同意の表示に使う）。
  coach_display_name?: string;
  coach_country_code?: string;
  // 担当コーチの表示言語（本体 #2023。翻訳同意の黄色枠の判定に使う）。コーチ本人には返らない。
  coach_locale?: string;
  // 同意の記録が無いまま言語が異なる相手と続いている相談があるとき、申込者にだけ返る（本体 #2023）。
  translation_consent_prompt?: { ref_type: "consultation"; ref_id: string } | null;
};
export const consultationStatus: Record<Consultation["status"], string> = {
  get draft() { return L("下書き"); }, get awaiting_payment() { return L("お支払い待ち"); }, get offered() { return L("コーチの受諾待ち"); }, get in_review() { return L("回答待ち"); }, get answered() { return L("回答済み"); }, get declined() { return L("辞退されました"); }, get expired() { return L("期限切れ"); }, get cancelled() { return L("取り下げ済み"); },
};
export function canClarify(c: Consultation, now = Date.now()): boolean {
  return c.status === "answered" && !c.clarify_body && !c.hidden && !c.purged && !!c.answered_at && now < new Date(c.answered_at).getTime() + 7 * 86400000;
}
