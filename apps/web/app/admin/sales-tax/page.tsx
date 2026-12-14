"use client";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch } from "@/lib/api";
import { useEffect, useState } from "react";

// US配線 A19: sales tax運用（州別売上・nexus閾値監視50%/80%・停止フラグ・
// 登録/申告期限・負債台帳）。閾値は二次情報由来で未確定、差し替え可能。
// 登録は実登録後に運営者が入力する。実申告・実納付はここでは行わない。

type StateView = {
  state: string; name: string; classification: string;
  open_under_threshold: boolean; threshold_cents: number;
  threshold_source: string; gross_sales_cents: number;
  net_sales_cents: number; tax_cents: number; tx_count: number;
  ratio_bps: number; alert_level: string; exceeded: boolean;
  hold_active: boolean; hold_reasons: string[]; registered: boolean;
};
type Overview = {
  states: StateView[];
  alerts: { State: string; Level: string }[];
  filing_obligations: { state: string; kind: string; due_date: string }[];
};

function dollars(cents: number) {
  return `$${(cents / 100).toLocaleString(undefined, { maximumFractionDigits: 2 })}`;
}

export default function SalesTaxAdminPage() {
  const { token } = useAuth();
  const [data, setData] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [reload, setReload] = useState(0);
  const [state, setState] = useState("PA");
  const [registeredOn, setRegisteredOn] = useState("");
  const [frequency, setFrequency] = useState("quarterly");
  const [threshold, setThreshold] = useState("");

  useEffect(() => {
    if (!token) return;
    apiFetch<Overview>("/v1/admin/sales-tax", { token })
      .then(setData)
      .catch((err) => setError(err instanceof Error ? err.message : "読み込めませんでした"));
  }, [token, reload]);

  async function act(path: string, method: string, body?: unknown) {
    if (!token) return;
    setError(""); setMessage("");
    try {
      await apiFetch(path, { method, token, body: body ? JSON.stringify(body) : undefined });
      setMessage("完了しました");
      setReload((n) => n + 1);
    } catch (err) {
      setError(err instanceof Error ? err.message : "失敗しました");
    }
  }

  if (!token) return <p className="p-4">ログインが必要です</p>;
  return (
    <main className="mx-auto max-w-5xl space-y-4 p-4">
      <h1 className="text-xl font-bold">sales tax運用（米国）</h1>
      <p className="text-sm">
        州別売上は申告州・請求先州の両方で集計（総額Pと純額P-Cを併記）。
        閾値50%/80%で運営へ通知し、80%で登録着手を判断します。
        WA・CTは売上税未確定＋健康データ、NVは健康データ、AK・COは売上税未確定で停止中。
        PA・WVは閾値未満で販売可（監視対象）。
      </p>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      {message ? <p className="text-sm">{message}</p> : null}
      <Button onClick={() => act("/v1/admin/sales-tax/nexus-check", "POST")}>nexus監視を実行</Button>
      <section className="space-y-2 rounded border p-4">
        <h2 className="font-semibold">登録・閾値の入力</h2>
        <div className="flex flex-wrap gap-2">
          <Input className="w-20" value={state} onChange={(e) => setState(e.target.value.toUpperCase())} />
          <Input type="date" value={registeredOn} onChange={(e) => setRegisteredOn(e.target.value)} />
          <select className="rounded border p-2" value={frequency} onChange={(e) => setFrequency(e.target.value)}>
            <option value="monthly">monthly</option>
            <option value="quarterly">quarterly</option>
            <option value="annual">annual</option>
          </select>
          <Button onClick={() => act(`/v1/admin/sales-tax/registrations/${state}`, "PUT",
            { registered_on: registeredOn, frequency })}>登録を保存</Button>
          <Input className="w-36" placeholder="閾値（セント）" value={threshold}
            onChange={(e) => setThreshold(e.target.value)} />
          <Button onClick={() => act(`/v1/admin/sales-tax/thresholds/${state}`, "PUT",
            { threshold_cents: Number(threshold), tx_threshold: 0, mode: "amount_only", source_note: "operator override" })}>
            閾値を差し替え
          </Button>
        </div>
      </section>
      {data?.filing_obligations.length ? (
        <section className="rounded border p-4">
          <h2 className="font-semibold">申告期限</h2>
          <ul className="text-sm">
            {data.filing_obligations.map((o, i) => (
              <li key={i}>{o.state} {o.kind} 期限 {o.due_date}</li>
            ))}
          </ul>
        </section>
      ) : null}
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead><tr className="text-left">
            <th>州</th><th>分類</th><th>総額P</th><th>純額P-C</th><th>税額</th>
            <th>件数</th><th>閾値</th><th>到達率</th><th>状態</th>
          </tr></thead>
          <tbody>
            {data?.states.map((s) => (
              <tr key={s.state} className="border-t">
                <td>{s.state}</td><td>{s.classification}</td>
                <td>{dollars(s.gross_sales_cents)}</td>
                <td>{dollars(s.net_sales_cents)}</td>
                <td>{dollars(s.tax_cents)}</td><td>{s.tx_count}</td>
                <td>{dollars(s.threshold_cents)}（{s.threshold_source}）</td>
                <td>{(s.ratio_bps / 100).toFixed(1)}%</td>
                <td>
                  {s.hold_active ? `停止: ${s.hold_reasons.join(",")}` : ""}
                  {s.open_under_threshold ? " 閾値未満販売可" : ""}
                  {s.registered ? " 登録済み" : ""}
                  {s.alert_level ? ` ${s.alert_level}` : ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </main>
  );
}
