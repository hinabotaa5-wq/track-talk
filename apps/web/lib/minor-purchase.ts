import { L } from "./i18n";
import { useCallback, useRef, useState } from "react";
import type { Profile } from "./types";

// (1) の購入前チェック。未成年（の可能性がある人）にだけ出す（本体 #1045、2026-11-13 の全員表示を置き換え）。
// 文案は運営者が 2026-11-13 に確定（#1045 でも不変）。変えたら API の purchaseNoticeVersion と文面の定数も上げる・直す
// （API は記録に文面を写し、テストでこのファイルの文面と突き合わせる）。
export const purchaseNoticeText = "未成年の方は、購入前に保護者の許可を取ってください。許可がない場合は購入できません。";
export const purchaseNoticeLabel = "保護者に許可をもらいました";
export const minorRefundNotice = "許可なく購入した場合は、本人または保護者の申立てで取り消して全額を返金します。";
export const minorPurchaseAmountLimitNotice = "この金額の申込みは、保護者と相談のうえ、お問い合わせからご連絡ください。";
export function minorPurchaseAmountLimitExceeded(amountYen: number) {
  return amountYen > 10000;
}

// purchaseNoticeShown は、購入前チェックを画面に出す相手か。判定は API が profile から行い（purchase_notice_required）、
// 支払いのときにも API が同じ判定で検証する。値が来ない（読み込み前・古い API）ときは安全側で出す。
export function purchaseNoticeShown(profile: Pick<Profile, "purchase_notice_required"> | null | undefined) {
  return profile?.purchase_notice_required !== false;
}

// 宣言の表示・操作の時刻（証跡として API に送り、記録に残す）。端末の時計による。
export type MinorDeclarationLog = { shownAt?: string; checkedAt?: string };

type MinorDeclarationBody = {
  guardian_permission?: boolean;
  guardian_permission_shown_at?: string;
  guardian_permission_checked_at?: string;
};

// チェックが必要な決済操作でAPIに送る本文。
export function minorDeclarationBody(required: boolean, checked: boolean, log: MinorDeclarationLog = {}): MinorDeclarationBody {
  if (!required) return {};
  const body: MinorDeclarationBody = { guardian_permission: checked };
  if (log.shownAt) body.guardian_permission_shown_at = log.shownAt;
  if (checked && log.checkedAt) body.guardian_permission_checked_at = log.checkedAt;
  return body;
}

// useMinorDeclaration は、宣言のチェックの状態と、表示した時刻・チェックを入れた時刻を持つ。
// 表示した時刻は最初に出した時のまま、チェックの時刻は最後にチェックを入れた時にする（外したら消す）。
export function useMinorDeclaration(registeredEmail?: string) {
  const [email, setEmail] = useState("");
  const address = email.trim();
  const emailError = !address ? L("保護者のメールアドレスを入力してください。")
    : !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(address) || [...address].length > 254 ? L("保護者のメールアドレスの形式を確認してください。")
    : address.toLowerCase() === registeredEmail?.trim().toLowerCase() ? L("本人の登録メールアドレスは使えません。保護者のメールアドレスを入力してください。") : "";
  const [checked, setCheckedState] = useState(false);
  const log = useRef<MinorDeclarationLog>({});
  const setChecked = useCallback((value: boolean) => {
    setCheckedState(value);
    log.current = { ...log.current, checkedAt: value ? new Date().toISOString() : undefined };
  }, []);
  const markShown = useCallback(() => {
    if (!log.current.shownAt) log.current = { ...log.current, shownAt: new Date().toISOString() };
  }, []);
  const reset = useCallback(() => {
    setEmail("");
    setCheckedState(false);
    log.current = {};
  }, []);
  const body = useCallback((required: boolean) => minorDeclarationBody(required, checked, log.current), [checked]);
  const reviewBody = (required: boolean) => required ? { ...body(true), guardian_email: address } : {};
  return { checked, setChecked, markShown, body, reset, reviewBody, guardian: { email, setEmail, emailError } };
}
