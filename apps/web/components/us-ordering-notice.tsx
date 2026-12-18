"use client";

import { useEffect, useState } from "react";
import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

// 本体 #1991：米国購入スイッチが閉じている間だけ、米国の利用者に「まだ申し込めない」ことを知らせる。
// 規約・同意画面の文言は変えず、この告知で実態に合わせる。スイッチを開ければ自動で消える。
export const usOrderingNotOpenText =
  "米国居住の方のお申し込みは、まだ受け付けていません。登録は今でもできます。受付を始めたらお知らせします。WA・CT・NV・AK・CO の5州にお住まいの方はお申し込みいただけません。";

export function UsOrderingNotOpenNotice() {
  return (
    <p role="note" data-testid="us-ordering-not-open" className="text-sm text-amber-200">
      {L(usOrderingNotOpenText)}
    </p>
  );
}

// 未ログインの登録画面用。米国を選んだときだけ受付状態を読む。取得に失敗したら閉じている側に倒す。
// 読み込み中は null（告知を出さない）。
export function useUSPurchaseOpen(enabled: boolean): boolean | null {
  const [open, setOpen] = useState<boolean | null>(null);
  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    apiFetch<{ us_purchase_open?: boolean }>("/v1/public/us-status")
      .then((data) => {
        if (!cancelled) setOpen(data.us_purchase_open === true);
      })
      .catch(() => {
        if (!cancelled) setOpen(false);
      });
    return () => {
      cancelled = true;
    };
  }, [enabled]);
  return enabled ? open : null;
}
