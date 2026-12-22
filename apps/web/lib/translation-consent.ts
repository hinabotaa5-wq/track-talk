// 翻訳同意（本体 #2023）。言語が異なるコーチへの申込みでは、申込みごとに黄色枠のチェックを必須にする。
// 文面の正本は components/translation-consent.tsx。版とチェック文言は API
// （translation_consent.go の translationConsentVersion）と一致させる。文面を変えたら版を上げ、API 側も合わせる。
// 撤回機能は無い（設定画面の同意・撤回は撤去した）。
import { currentLocale } from "@/lib/i18n";

// translation-2026-12-23: 翻訳の委託先を Anthropic から OpenAI に変更（2026-12-23 運営者決定）。同意の条件（言語が異なる
// コーチへの申込みでのみ表示・チェック必須・同じ言語では出さない・撤回なし）は変えない。
export const translationConsentVersion = "translation-2026-12-23";
export const translationConsentLabel = "上記を確認し、この申込みのやり取りを翻訳することに同意します";

// translationConsentNeeded は、黄色枠を出してチェックを必須にするか。
// coachLocale は API がコーチの登録国から決めた言語（JP=ja、それ以外=en、本体 #2097）で、
// コーチ本人のブラウザ言語ではない。いまの表示言語（選手側のブラウザ言語）と異なるときだけ出す。
// コーチの言語が読めない・欠けている場合は安全側で出す。
// サーバーが欄エラー translation_consent を返したら（forced）、画面側の判定によらず出す。
export function translationConsentNeeded(coachLocale: string | null | undefined, forced = false): boolean {
  if (forced) return true;
  if (coachLocale !== "ja" && coachLocale !== "en") return true;
  return coachLocale !== currentLocale();
}

export type TranslationConsentBody = {
  translation_consent?: boolean;
  translation_consent_version?: string;
};

// 申込リクエストに足す本文。枠を出しているときだけ送る（同じ言語では送らない）。
export function translationConsentBody(required: boolean, checked: boolean): TranslationConsentBody {
  if (!required) return {};
  return { translation_consent: checked, translation_consent_version: translationConsentVersion };
}

// isTranslationConsentFieldError は、サーバーの欄エラーに translation_consent が含まれるか。
export function isTranslationConsentFieldError(err: unknown): boolean {
  const fields = (err as { fields?: Record<string, string> } | null)?.fields;
  return !!fields && typeof fields === "object" && "translation_consent" in fields;
}
