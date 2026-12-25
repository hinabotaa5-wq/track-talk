"use client";

import { validateLength } from "@/lib/validate-length";
import { Input } from "@/components/ui/input";
import { useState } from "react";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { L } from "@/lib/i18n";
import { useActionLock } from "@/lib/use-action-lock";

type Reward = {
  id: string;
  coach_id: string;
  name: string;
  amount_minor: number;
  completed_at: string;
  remittance_id: string | null;
};

const endpoint = "/v1/admin/coaching/remittances/wise";
const total = (rows: Reward[]) => rows.reduce((n, row) => n + row.amount_minor, 0);
const usd = (rows: Reward[]) => "USD " + (total(rows) / 100).toFixed(2);

export function WiseRewardsAdmin({ token }: { token: string }) {
  const [rewards, setRewards] = useState<Reward[] | null>(null);
  const [selected, setSelected] = useState<Reward[]>([]);
  const [reference, setReference] = useState("");
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();
  const confirm = useConfirm();
  const groups = new Map<string, Reward[]>();
  for (const row of rewards ?? []) {
    if (!groups.has(row.coach_id)) groups.set(row.coach_id, []);
    groups.get(row.coach_id)!.push(row);
  }

  async function load() {
    if (!acquire()) return;
    setSelected([]);
    setReference("");
    setMessage("");
    try {
      const data = await apiFetch<{ rewards: Reward[] }>(endpoint, { token });
      setRewards(data.rewards ?? []);
    } catch {
      setRewards(null);
      setMessage(L("未送金のUSD報酬を取得できませんでした"));
    } finally {
      release();
    }
  }

  async function record() {
    const first = selected[0];
    const ref = reference.trim();
    if (!first || !ref || !acquire()) return;
    try {
      const ok = await confirm({
        title: L("Wiseの送金実績を記録しますか？"),
        body: L("{name} に送金済みの報酬 {count}件、合計 {amount} を記録します。参照番号：{ref}", {
          name: first.name, count: selected.length, amount: usd(selected), ref,
        }),
        confirmLabel: L("送金済みにする"),
      });
      if (!ok) return;
      await apiFetch(endpoint, {
        token, method: "POST",
        body: JSON.stringify({
          coach_id: first.coach_id, reward_ids: selected.map(row => row.id),
          amount_minor: total(selected), external_reference: ref, remittance_id: first.remittance_id,
        }),
      });
      setRewards(null);
      setSelected([]);
      setReference("");
      setMessage(L("USD報酬の送金を記録しました"));
    } catch (error) {
      setMessage(error instanceof ApiRequestError ? error.message : L("送金を記録できませんでした"));
      setRewards(null);
      setSelected([]);
      setReference("");
    } finally {
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-xl border border-white/15 p-3 text-sm">
      <h2 className="font-bold">{L("USD報酬の送金記録")}</h2>
      <p>{L("Wiseで送金した後に、手数料を除く報酬全額を記録します。この操作で送金は行いません。")}</p>
      <Button type="button" disabled={pending} onClick={load}>{L("未送金のUSD報酬を取得")}</Button>
      {message && <p role="status">{message}</p>}
      {rewards?.length === 0 && <p>{L("未送金のUSD報酬はありません")}</p>}
      {Array.from(groups, ([id, rows]) => (
        <fieldset key={id} disabled={pending} className="space-y-1 border-t border-white/15">
          <legend className="font-semibold">{rows[0].name} · {L("{count}件", { count: rows.length })} · {usd(rows)}</legend>
          {rows.map(row => {
            const checked = selected.includes(row);
            const first = selected[0];
            const incompatible = first && (first.coach_id !== id || first.remittance_id !== row.remittance_id);
            return (
              <label key={row.id} className="flex min-h-11 flex-wrap items-center gap-2">
                <input type="checkbox" checked={checked} disabled={incompatible} onChange={() => {
                  if (row.remittance_id) {
                    setSelected(checked ? [] : rows.filter(r => r.remittance_id === row.remittance_id));
                  } else {
                    setSelected(checked ? selected.filter(r => r !== row) : [...selected, row]);
                  }
                  setReference("");
                }} />
                {row.completed_at.slice(0, 10)} · {usd([row])}
                {row.remittance_id && <span>{L("既存の送金分を一括選択")}</span>}
              </label>
            );
          })}
        </fieldset>
      ))}
      {selected.length > 0 && (
        <div className="space-y-2">
          <p>{selected[0].name} · {L("{count}件", { count: selected.length })} · {usd(selected)}</p>
          <label className="block">{L("送金の参照番号（必須）")}
            <Input className="block min-h-11 w-full rounded border border-white/20 bg-transparent px-2"
              required charLimit={200} value={reference} disabled={pending}
              onChange={event => setReference(event.target.value)} />
          </label>
          <Button type="button" disabled={pending || !reference.trim()} onClickCapture={validateLength} onClick={record}>{L("送金記録を確認する")}</Button>
        </div>
      )}
    </section>
  );
}
