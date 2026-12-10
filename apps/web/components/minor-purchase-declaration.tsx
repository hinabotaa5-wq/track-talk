"use client";
import { L } from "@/lib/i18n";

import { useEffect } from "react";
import { minorPurchaseAmountLimitExceeded, minorPurchaseAmountLimitNotice, minorRefundNotice, purchaseNoticeLabel, purchaseNoticeText } from "@/lib/minor-purchase";

// 未成年（の可能性がある人）が購入のたびに確認するチェック（本体 #1045。出すかは lib/minor-purchase.ts の purchaseNoticeShown）。
// 画面を開くたび未チェックから始め、APIでも検証する。
// onShown は画面に出した時に呼ぶ（表示した時刻を証跡として残すため）。
export function MinorPurchaseDeclaration({ checked, onChange, onShown, disabled, amountYen }: { checked: boolean; onChange: (checked: boolean) => void; onShown?: () => void; disabled?: boolean; amountYen?: number }) {
  useEffect(() => {
    onShown?.();
  }, [onShown]);
  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm">
      <p>{L(purchaseNoticeText)}</p>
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
      <p className="text-xs text-slate-300">{L(minorRefundNotice)}</p>
      {amountYen !== undefined && minorPurchaseAmountLimitExceeded(amountYen) ? <p className="text-xs font-semibold text-amber-200">{L(minorPurchaseAmountLimitNotice)}</p> : null}
    </div>
  );
}
