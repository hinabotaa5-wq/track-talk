"use client";
import { Input } from "@/components/ui/input";
import { L } from "@/lib/i18n";

import { useEffect } from "react";
import { minorPurchaseAmountLimitExceeded, minorPurchaseAmountLimitNotice, purchaseNoticeLabel, purchaseNoticeText } from "@/lib/minor-purchase";

// 未成年（の可能性がある人）が購入のたびに確認するチェック（本体 #1045。出すかは lib/minor-purchase.ts の purchaseNoticeShown）。
// 画面を開くたび未チェックから始め、APIでも検証する。
// onShown は画面に出した時に呼ぶ（表示した時刻を証跡として残すため）。
export function MinorPurchaseDeclaration({ guardian, checked, onChange, onShown, disabled, amountYen }: { guardian?: { email: string; setEmail: (email: string) => void; emailError: string }; checked: boolean; onChange: (checked: boolean) => void; onShown?: () => void; disabled?: boolean; amountYen?: number }) {
  useEffect(() => {
    onShown?.();
  }, [onShown]);
  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm">
      <p>{L(purchaseNoticeText)}</p>
      {guardian ? <>
        <p>{L("やり取りはTrackTalk内だけで行ってください。サービス外でコーチから連絡が来たら、応じずに保護者と運営に知らせてください。")}</p>
        <label className="block font-semibold">{L("保護者のメールアドレス")}
          <Input className="mt-1 block w-full rounded-lg bg-slate-900 p-3" type="email" required charLimit={254} autoComplete="off" disabled={disabled} value={guardian.email} onChange={e => guardian.setEmail(e.target.value)} />
        </label>
        <p>{L("購入後、保護者に購入通知メールを送ります。このアドレスは購入通知、安全に関する連絡、取消し・返金対応にのみ使い、宣伝には使いません。")}</p>
        {(checked || guardian.email) && guardian.emailError ? <p role="alert" className="text-amber-200">{guardian.emailError}</p> : null}
      </> : null}
      <label className="flex items-start gap-2 font-semibold text-slate-100">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0"
          checked={checked}
          disabled={disabled}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span>{L(purchaseNoticeLabel)}</span>
      </label>
      {amountYen !== undefined && minorPurchaseAmountLimitExceeded(amountYen) ? <p className="text-xs font-semibold text-amber-200">{L(minorPurchaseAmountLimitNotice)}</p> : null}
    </div>
  );
}
