"use client";

import { useEffect, useState } from "react";
import { apiFetch } from "@/lib/api";
import { formatBasePrice, type BaseCurrency } from "@/lib/base-price";
import { L } from "@/lib/i18n";

// A13 (CM-07): 合意通貨報酬の明細。注文・単位・基準額・報酬率・報酬額・
// 取消し・相殺・送金通貨・送金額・送金日をそのまま表示する。
export type CoachRewardLine = {
  id: string;
  coach_id: string;
  order_id: string;
  unit_id: string;
  unit_kind: string;
  base_currency: BaseCurrency;
  base_amount_minor: number;
  rate_bps: number;
  reward_amount_minor: number;
  cancellation_minor: number;
  offset_minor: number;
  net_amount_minor: number;
  status: string;
  route: string;
  closing_date: string;
  pay_earliest: string;
  pay_latest: string;
  carried_over: boolean;
  remittance_currency: string;
  remittance_amount_minor: number;
  remittance_date: string | null;
};

const statusLabels: Record<string, string> = {
  accrued: "計上済み",
  partially_cancelled: "一部取消し",
  cancelled: "取消し",
  paid: "送金済み",
};

export function CoachRewardLines({ lines }: { lines: CoachRewardLine[] }) {
  if (lines.length === 0) {
    return <p className="text-sm text-slate-300">{L("合意通貨の報酬明細はまだありません")}</p>;
  }
  return (
    <ul className="space-y-2" data-testid="coach-reward-lines">
      {lines.map((line) => (
        <li key={line.id} className="rounded-md border border-white/10 p-3 text-sm">
          <p className="font-semibold">
            {formatBasePrice({ currency: line.base_currency, amount_minor: line.net_amount_minor })}
            <span className="ml-2 text-xs text-slate-300">{L(statusLabels[line.status] ?? line.status)}</span>
          </p>
          <p className="text-xs text-slate-300">
            {L("注文 {v0}／単位 {v1}／基準額 {v2}／報酬率 {v3}%", {
              v0: line.order_id,
              v1: line.unit_id,
              v2: formatBasePrice({ currency: line.base_currency, amount_minor: line.base_amount_minor }),
              v3: String(line.rate_bps / 100),
            })}
          </p>
          <p className="text-xs text-slate-300">
            {L("報酬 {v0}／取消し {v1}／相殺 {v2}／締め日 {v3}／支払い {v4}〜{v5}", {
              v0: formatBasePrice({ currency: line.base_currency, amount_minor: line.reward_amount_minor }),
              v1: formatBasePrice({ currency: line.base_currency, amount_minor: line.cancellation_minor }),
              v2: formatBasePrice({ currency: line.base_currency, amount_minor: line.offset_minor }),
              v3: line.closing_date,
              v4: line.pay_earliest,
              v5: line.pay_latest,
            })}
          </p>
          <p className="text-xs text-slate-300">
            {line.remittance_date
              ? L("送金 {v0} {v1}（{v2}）", {
                  v0: line.remittance_currency,
                  v1: formatBasePrice({ currency: line.base_currency, amount_minor: line.remittance_amount_minor }),
                  v2: line.remittance_date,
                })
              : L("送金は未実施です")}
            {line.carried_over ? L("／繰り越し") : ""}
          </p>
        </li>
      ))}
    </ul>
  );
}

export function CoachRewardsSection({ token }: { token: string | null }) {
  const [lines, setLines] = useState<CoachRewardLine[] | null>(null);
  useEffect(() => {
    if (!token) return;
    let alive = true;
    apiFetch<{ rewards: CoachRewardLine[] }>("/v1/coach/me/rewards", { token })
      .then((d) => { if (alive) setLines(d.rewards); })
      .catch(() => { if (alive) setLines([]); });
    return () => { alive = false; };
  }, [token]);
  return (
    <section className="space-y-2">
      <h2 className="text-base font-bold">{L("合意通貨の報酬明細")}</h2>
      {lines === null
        ? <p className="text-sm text-slate-300">{L("読み込み中...")}</p>
        : <CoachRewardLines lines={lines} />}
    </section>
  );
}
