import { identityVerifiedDisplayEnabled } from "./features";
import { currentLocale, L } from "./i18n";
import type { BestRecordDisplay, PublicCoach } from "./types";

// 英語表示のときだけ、コーチプロフィールの訳文を使う共通ヘルパー（本体 #824）。
// locale が en で、対応する *_en が空でない文字列のときだけ訳文。それ以外は原文。項目単位でフォールバックする。
export function coachDisplayText(original: string | null | undefined, translated: string | null | undefined): string | null {
  if (currentLocale() === "en" && typeof translated === "string" && translated !== "") {
    return translated;
  }
  return original ?? null;
}

// 名前以外の項目（ひとこと・実績・記録）。英語表示で訳が無く原文が日本語なら、
// 日本語を残さず項目自体を出さない（英語化 R-15）。名前は固有名詞のため
// coachDisplayText のまま原文を出す。
export function coachDisplayFieldText(original: string | null | undefined, translated: string | null | undefined): string | null {
  const text = coachDisplayText(original, translated);
  if (currentLocale() === "en" && text !== null && /[぀-ヿ㐀-鿿]/.test(text)) return null;
  return text;
}

// コーチ名の下に出す読み（本体 #1386、持ち方は #1888 で DB の運営専用項目へ移行）。
// 読みは運営が管理画面からだけ設定し、コーチ本人は変更できない。日本語表示のときだけ、
// 設定された値をそのまま出す。英語表示・未設定（空）では null（自動推定やフォールバックは作らない）。
export function coachKanaReading(nameKana: string | null | undefined): string | null {
  if (currentLocale() !== "ja" || typeof nameKana !== "string") return null;
  const kana = nameKana.trim();
  return kana === "" ? null : kana;
}

// 記録ピルに出す文言（本体 #1191）。表示モードが 'active_coach' のときは記録の代わりに固定文言「現役コーチ」を出す。
// タグは翻訳パイプライン（coach_profile_translations）ではなく辞書引きの固定文言。記録が空でもタグは出す。
// それ以外（'best_record'・古い API で未定義）は従来どおり記録の表示文を返す。
export function coachRecordPillText(coach: { best_record?: string | null; best_record_en?: string | null; best_record_display?: BestRecordDisplay | null }): string | null {
  if (coach.best_record_display === "active_coach") return L("現役コーチ");
  return coachDisplayFieldText(coach.best_record, coach.best_record_en);
}

// コーチの国コード（ISO 3166-1 alpha-2 の大文字2字）から国旗の絵文字を作る（本体 #932）。
// regional indicator 記号を2つ並べるだけで、画像や依存は使わない。形が合わないときは空文字（例外を投げない）。
export function countryFlagEmoji(code: string | null | undefined): string {
  if (typeof code !== "string" || !/^[A-Z]{2}$/.test(code)) return "";
  return String.fromCodePoint(...Array.from(code, (ch) => 0x1f1e6 + ch.charCodeAt(0) - 65));
}

// 本人確認表示の可否はここ1か所で決める（本体 #1199）。詳細のピルと一覧のバッジは必ずこの2関数を通す。
// フラグ（NEXT_PUBLIC_IDENTITY_VERIFIED_DISPLAY_ENABLED）が立っていない間は、担い手が分かっていても全員分出さない。

// コーチ詳細に出す本人確認のピルの文言（本体 #1155・#1199）。担い手の名前（Stripe／Wise）を明示し、見出しは付けない。
// 未確認（null）や古い API（undefined）、表示フラグがオフのときは null を返し、何も出さない。
export function coachIdentityVerifiedText(verifier: PublicCoach["identity_verifier"]): string | null {
  if (!identityVerifiedDisplayEnabled) return null;
  if (verifier === "stripe") return L("Stripe による本人確認が完了しています");
  if (verifier === "wise") return L("Wise による本人確認が完了しています");
  return null;
}

// 一覧カードの「本人確認済み」バッジを出すか（本体 #1155・#1199）。表示フラグがオンで、担い手が分かっているときだけ。
export function coachIdentityVerified(verifier: PublicCoach["identity_verifier"]): boolean {
  if (!identityVerifiedDisplayEnabled) return false;
  return verifier === "stripe" || verifier === "wise";
}
