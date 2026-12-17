"use client";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { L } from "@/lib/i18n";
import { useCallback, useEffect, useState } from "react";

// A16 (CM-11): 運用監視・注文検索/出力・Tier1停止/再開。
// 停止は新規販売のみ止め、履行・返金は継続する。再開はチェックリスト全項目必須。
// 本体 #1960: 停止は日本・米国の新規申込と未払い支払い画面の開き直しを
// 実際に止める (米国販売式の Tier1 にも同期)。発行済みの支払い画面は
// 期限まで支払える場合があり、その完了は既存注文の履行として処理される。

export type SalesGate = {
  stopped: boolean;
  stopped_by: string;
  reason: string;
  stopped_at: string;
  can_start_new_sale: boolean;
  can_fulfill_existing: boolean;
  can_refund: boolean;
  resume_checklist: string[];
};

export type OpsMonitoring = {
  open_orders: number;
  pending_refunds: number;
  oldest_refund_wait_days: number;
  support_awaiting_reply: number;
  warnings: { kind: string; target: string; age_days: number; message: string }[];
  sales_gate: SalesGate;
};

export type OpsRecord = {
  id: string;
  coach_id: string;
  country: string;
  state: string;
  product: string;
  status: string;
  currency: string;
  amount: number;
  created_at: string;
};

const checklistLabels: Record<string, string> = {
  cause_resolved: "停止理由が解消した",
  refunds_reviewed: "承認済み返金と滞留を確認した",
  fulfillment_reviewed: "既存注文の履行状態を確認した",
  coaches_notified: "影響するコーチへ再開を伝えた",
  monitoring_checked: "監視指標に未対応の警告が残っていない",
};

export function OpsMonitoringView({ data }: { data: OpsMonitoring }) {
  const gate = data.sales_gate;
  return (
    <div className="space-y-2 text-sm">
      <p>
        {L("進行中注文 {v0}件／返金待ち {v1}件（最長 {v2}日）", {
          v0: data.open_orders, v1: data.pending_refunds, v2: data.oldest_refund_wait_days,
        })}
      </p>
      <p>
        {L("販売状態: {v0}／新規販売 {v1}／履行 {v2}／返金 {v3}", {
          v0: gate.stopped ? L("停止中（理由: {v0}）", { v0: gate.reason }) : L("販売中"),
          v1: gate.can_start_new_sale ? L("可") : L("停止"),
          v2: gate.can_fulfill_existing ? L("継続") : L("停止"),
          v3: gate.can_refund ? L("継続") : L("停止"),
        })}
      </p>
      <p className="text-muted-foreground">
        {L("停止すると日本・米国の新規申込と未払い支払い画面の開き直しが止まります。既存注文の履行と返金は継続し、発行済みの支払い画面は期限まで支払える場合があります。")}
      </p>
      {data.warnings.length > 0 ? (
        <ul className="list-disc pl-5">
          {data.warnings.map((warning) => (
            <li key={`${warning.kind}:${warning.target}`}>{warning.message}</li>
          ))}
        </ul>
      ) : (
        <p>{L("警告はありません。")}</p>
      )}
    </div>
  );
}

export function AdminOps({ token }: { token: string }) {
  const [data, setData] = useState<OpsMonitoring | null>(null);
  const [records, setRecords] = useState<OpsRecord[]>([]);
  const [query, setQuery] = useState("");
  const [reason, setReason] = useState("");
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setData(await apiFetch<OpsMonitoring>("/v1/admin/ops/monitoring", { token }));
  }, [token]);

  useEffect(() => {
    let cancelled = false;
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 初回取得で監視値を入れるため
    load().catch((err) => {
      if (!cancelled) {
        setError(err instanceof ApiRequestError ? err.message : "読み込めませんでした");
      }
    });
    return () => {
      cancelled = true;
    };
  }, [load]);

  async function search() {
    setError("");
    try {
      const params = new URLSearchParams();
      if (query.trim()) params.set("q", query.trim());
      const found = await apiFetch<{ records: OpsRecord[] }>(
        `/v1/admin/ops/orders${params.size ? `?${params}` : ""}`,
        { token },
      );
      setRecords(found.records);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "検索できませんでした");
    }
  }

  async function stop() {
    setError("");
    try {
      await apiFetch("/v1/admin/ops/sales-stop", {
        token,
        method: "POST",
        body: JSON.stringify({ reason }),
      });
      setReason("");
      await load();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "停止できませんでした");
    }
  }

  async function resume() {
    if (!data) return;
    setError("");
    try {
      await apiFetch("/v1/admin/ops/sales-resume", {
        token,
        method: "POST",
        body: JSON.stringify({
          checklist: data.sales_gate.resume_checklist.filter((item) => checked[item]),
        }),
      });
      setChecked({});
      await load();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "再開できませんでした");
    }
  }

  const gate = data?.sales_gate;
  const allChecked =
    gate !== undefined && gate.resume_checklist.every((item) => checked[item]);

  return (
    <div className="space-y-4">
      <h1 className="text-lg font-semibold">{L("運用監視")}</h1>
      {error ? <p className="text-sm text-destructive">{error}</p> : null}
      {data === null ? (
        <p className="text-sm text-muted-foreground">{L("読み込み中…")}</p>
      ) : (
        <OpsMonitoringView data={data} />
      )}

      <div className="space-y-2">
        <h2 className="font-semibold">{L("注文記録の検索・出力")}</h2>
        <div className="flex gap-2">
          <Input
            name="ops_query"
            className="min-w-0 flex-1"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="注文ID・コーチID・国・状態"
          />
          <Button className="shrink-0 whitespace-nowrap" onClick={() => void search()}>{L("検索")}</Button>
        </div>
        <p className="text-sm">
          {L("CSV出力は許可リスト列のみです。出力操作は監査ログに記録されます。")}
        </p>
        <ul className="space-y-1 text-sm">
          {records.map((record) => (
            <li key={record.id}>
              {record.id}／{record.country}
              {record.state ? `-${record.state}` : ""}／{record.product}／
              {record.status}／{record.currency} {record.amount}
            </li>
          ))}
        </ul>
      </div>

      {gate && !gate.stopped ? (
        <div className="space-y-2">
          <h2 className="font-semibold">{L("新規販売の停止（Tier1）")}</h2>
          <p className="text-sm">{L("停止すると日本・米国の新規申込と未払い支払い画面の開き直しが止まります。既存注文の履行と返金は継続し、発行済みの支払い画面は期限まで支払える場合があります。")}</p>
          <div className="flex gap-2">
            <Input
              name="stop_reason"
              className="min-w-0 flex-1"
              value={reason}
              onChange={(event) => setReason(event.target.value)}
              placeholder="停止理由（必須）"
            />
            <Button className="shrink-0 whitespace-nowrap" disabled={!reason.trim()} onClick={() => void stop()}>
              {L("停止する")}
            </Button>
          </div>
        </div>
      ) : null}

      {gate && gate.stopped ? (
        <div className="space-y-2">
          <h2 className="font-semibold">{L("販売の再開")}</h2>
          {gate.resume_checklist.map((item) => (
            <label key={item} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                name={`resume_${item}`}
                checked={checked[item] === true}
                onChange={(event) =>
                  setChecked((prev) => ({ ...prev, [item]: event.target.checked }))
                }
              />
              {L(checklistLabels[item] ?? item)}
            </label>
          ))}
          <Button disabled={!allChecked} onClick={() => void resume()}>
            {L("再開する")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
