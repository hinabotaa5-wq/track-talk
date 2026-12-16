import { currentLocale, hasEnglish, L, localizeJaDate } from "./i18n";

// 契約チャットのシステムメッセージ（英語化 R-13）。
// 保存済み本文は日本語の固定文・定型文なので、英語表示では辞書と
// パターン組み立てで英語にする。既存保存分（system_kind が無い
// supportAudit 経由分を含む）も本文一致で拾う。
// 不在日の理由はコーチが書いた文なので原文のまま残す。

const absenceDeclared =
  /^【不在日の申告】(.+?)〜(.+?)（復帰は(.+?)・(\d+)日間）。理由: ([\s\S]*)\n延長する場合の新しい終了日は(.+?)です（追加料金はなく、価格と内容は変わりません）。延長は選手とコーチ双方の同意があったときだけ成立します。$/;
const absenceAgreed =
  /^【不在日の延長が成立しました】不在(\d+)日間（(.+?)〜(.+?)）。契約の終了日は(.+?)から(.+?)に変わりました。追加料金はなく、価格と内容は変わりません。選手の同意(・保護者の同意)?、コーチの同意があり、変更の内容は契約の画面でも確認できます。$/;

export function isSystemMessageBody(body: string, systemKind?: string | null): boolean {
  if (systemKind) return true;
  return hasEnglish(body) || absenceDeclared.test(body) || absenceAgreed.test(body);
}

// 英語表示なら英語文、日本語表示なら原文を返す。システム文でなければ null。
export function systemMessageText(body: string, systemKind?: string | null): string | null {
  if (!isSystemMessageBody(body, systemKind)) return null;
  if (currentLocale() !== "en") return body;
  const declared = body.match(absenceDeclared);
  if (declared) {
    const [, from, to, back, days, reason, newEnd] = declared;
    return `[Absence declared] ${localizeJaDate(from)}–${localizeJaDate(to)} (returning ${localizeJaDate(back)}, ${days} ${days === "1" ? "day" : "days"}). Reason: ${reason}\nIf extended, the new contract end date is ${localizeJaDate(newEnd)} (no additional charge; price and content are unchanged). The extension takes effect only with the agreement of both the athlete and the coach.`;
  }
  const agreed = body.match(absenceAgreed);
  if (agreed) {
    const [, days, from, to, originalEnd, newEnd, guardian] = agreed;
    return `[Absence extension agreed] ${days} ${days === "1" ? "day" : "days"} absent (${localizeJaDate(from)}–${localizeJaDate(to)}). The contract end date changed from ${localizeJaDate(originalEnd)} to ${localizeJaDate(newEnd)}. There is no additional charge, and the price and content are unchanged. The athlete${guardian ? ", the guardian," : ""} and the coach have agreed; the change can also be checked on the contract screen.`;
  }
  if (hasEnglish(body)) return L(body);
  // 未知のシステム文は日本語を残さず一般文にする。
  return "A system update was recorded for this contract.";
}
