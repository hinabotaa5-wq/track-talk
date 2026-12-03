"use client";
import { L } from "@/lib/i18n";

import { looksLikeSolicitation, solicitationWarningText } from "@/lib/solicitation";

type SolicitationGuardOptions = {
  // 判定（既定は全面警告の looksLikeSolicitation）。コーチの添削回答だけ私的な誘導に絞った判定を渡す（本体 #1153）。
  detect?: (text: string) => boolean;
  // 警告文（日本語。L で英訳する）。
  warningText?: string;
};
import { useRef, useState } from "react";

// ContactNotice は、コーチングのテキストの接点に常に出す注意文。
export function ContactNotice({ className = "" }: { className?: string }) {
  return <span className={`block text-xs text-slate-300 ${className}`}>{L("外部の連絡先（URL・メールアドレス・電話番号・SNSのID）は送れません。")}</span>;
}

// useSolicitationGuard は、勧誘に使われやすい言葉があるとき、最初の送信だけ止めて警告する。
// 同じ文のまま、もう一度押すと送る（警告だけで、送信は止めない）。
export function useSolicitationGuard({ detect = looksLikeSolicitation, warningText = solicitationWarningText }: SolicitationGuardOptions = {}) {
  const confirmed = useRef<string | null>(null);
  const [warning, setWarning] = useState(false);
  function allow(text: string): boolean {
    if (!detect(text)) {
      setWarning(false);
      return true;
    }
    if (confirmed.current === text) {
      setWarning(false);
      return true;
    }
    confirmed.current = text;
    setWarning(true);
    return false;
  }
  const node = warning ? <p role="alert" className="rounded-lg border border-amber-400/40 bg-amber-500/15 p-2 text-sm text-amber-100">{L(warningText)}</p> : null;
  return { allow, warning: node };
}
