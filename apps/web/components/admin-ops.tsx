"use client";

import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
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

type RefundGroup = { source: string; label: string; count: number; oldest_days: number; unknown_start?: boolean };

export type OpsMonitoring = {
  open_orders_breakdown: {us: number; jpy_review: number; contracts: number};
  pending_refunds_breakdown: RefundGroup[];
  failed_refunds: number;
  failed_refunds_breakdown: RefundGroup[];
  support_oldest_days: number;
  open_orders: number;
  pending_refunds: number;
  oldest_refund_wait_days: number;
  support_awaiting_reply: number;
  warnings: { source: string; kind: string; target: string; age_days: number; message: string }[];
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
  refunds_reviewed: "日本円・米ドルの返金待ちと滞留を確認した",
  fulfillment_reviewed: "既存注文の履行状態を確認した",
  coaches_notified: "影響するコーチへ再開を伝えた",
  monitoring_checked: "監視指標に未対応の警告が残っていない",
};

export function OpsMonitoringView({ data }: { data: OpsMonitoring }) {
  const gate = data.sales_gate;
  const orders = data.open_orders_breakdown;
  const groups = (rows: RefundGroup[]) => rows.map(row =>
    L("{v0} {v1}件（{v2}）", {
      v0: row.label, v1: row.count,
      v2: row.unknown_start ? L("起点不明あり") : L("最長 {v0}日", { v0: row.oldest_days }),
    })
  ).join("／");
  return (
    <div className="space-y-2 text-sm">
      <p>{L("進行中注文 {v0}件（米国 {v1}注文／円建て添削 {v2}件／契約 {v3}件）", {
        v0: data.open_orders, v1: orders.us, v2: orders.jpy_review, v3: orders.contracts,
      })}</p>
      <p>{L("返金待ち {v0}件", { v0: data.pending_refunds })}　{groups(data.pending_refunds_breakdown)}</p>
      <p>{L("要手動対応 {v0}件", { v0: data.failed_refunds })}　{groups(data.failed_refunds_breakdown)}</p>
      <p>{L("未返信サポート {v0}件（最長 {v1}日）", {
        v0: data.support_awaiting_reply, v1: data.support_oldest_days,
      })}</p>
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

// 実行プロンプト A（2026-12-23）: 米国露出カウンタ（警告・上限停止・168時間・fail-closed）の
// 現在値・停止の有無・停止理由・解除の条件を運営者が確認できるようにする。表示だけで操作は置かない
// （手動解除ボタンは作らない）。集計障害は上限到達と分けて出す。
export type USExposureStatus = {
  count: number;
  limit_count: number;
  warn_at: number;
  warned_at: string | null;
  started_at: string | null;
  halted: boolean;
  halt_reason: "" | "limit_reached" | "not_started" | "aggregation_error";
  aggregation_error_since: string | null;
  cutoff_active: boolean;
  cutoff_trigger: string;
  cutoff_reason: string;
  us_purchase_enabled: boolean;
};

function usExposureHaltLabel(reason: USExposureStatus["halt_reason"]): string {
  switch (reason) {
    case "limit_reached":
      return L("上限到達");
    case "not_started":
      return L("露出期間が未開始（起点が未記録）");
    case "aggregation_error":
      return L("集計障害（上限到達ではありません）");
    default:
      return "";
  }
}

function usExposureReleaseText(reason: USExposureStatus["halt_reason"]): string {
  switch (reason) {
    case "limit_reached":
      return L("時間経過や支払い画面の失効で直近168時間の件数が上限を下回ると、自動で再開します。");
    case "not_started":
      return L("運営者が露出期間を開始するまで止まります。");
    case "aggregation_error":
      return L("集計（データベースの読み書き）が回復すると自動で再開します。回復までは米国の注文を受け付けません（fail-closed）。");
    default:
      return "";
  }
}

export function USExposureStatusView({ data }: { data: USExposureStatus }) {
  return (
    <div className="space-y-1 text-sm" data-testid="us-exposure-status">
      <p>
        {L("直近168時間の件数: {v0}／上限 {v1}件（{v2}件で警告{v3}）", {
          v0: data.count,
          v1: data.limit_count,
          v2: data.warn_at,
          v3: data.warned_at && data.count >= data.warn_at ? L("・送信済み") : "",
        })}
      </p>
      <p>
        {data.started_at
          ? L("露出開始: {v0}", { v0: formatDateTime(data.started_at) })
          : L("露出期間: 未開始")}
      </p>
      {data.halted ? (
        <div className="space-y-1 text-destructive" data-halt-reason={data.halt_reason}>
          <p className="font-semibold">
            {L("米国の新規注文を止めています（停止理由: {v0}）", { v0: usExposureHaltLabel(data.halt_reason) })}
          </p>
          <p>{L("解除の条件: {v0}", { v0: usExposureReleaseText(data.halt_reason) })}</p>
        </div>
      ) : (
        <p>{L("露出カウンタによる停止はありません。")}</p>
      )}
      {data.aggregation_error_since ? (
        <p className="text-destructive">
          {L("集計障害を観測しています（{v0}から、このサーバーでの観測）。", {
            v0: formatDateTime(data.aggregation_error_since),
          })}
        </p>
      ) : null}
      {data.cutoff_active ? (
        <p className="text-destructive">
          {L("自動遮断も作動中です（種類: {v0}）。", { v0: data.cutoff_trigger })}
        </p>
      ) : null}
      {!data.us_purchase_enabled ? <p>{L("米国購入のスイッチは OFF です。")}</p> : null}
    </div>
  );
}

export function USExposureStatusPanel({ token }: { token: string }) {
  const [data, setData] = useState<USExposureStatus | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let cancelled = false;
    apiFetch<USExposureStatus>("/v1/admin/us-exposure", { token })
      .then((got) => {
        if (!cancelled) setData(got);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  return (
    <div className="space-y-2">
      <h2 className="font-semibold">{L("米国露出カウンタ")}</h2>
      {failed ? (
        <p className="text-sm text-destructive" role="alert">
          {L("露出カウンタの状態を読めません。集計障害のときは米国の新規注文が止まります（fail-closed）。")}
        </p>
      ) : data === null ? (
        <p className="text-sm text-muted-foreground">{L("読み込み中…")}</p>
      ) : (
        <USExposureStatusView data={data} />
      )}
    </div>
  );
}

type AlertTestResult =
  | { kind: "sent" }
  | { kind: "setup"; code: string }
  | { kind: "cooldown" }
  | { kind: "daily_limit" }
  | { kind: "failed" };

function alertTestSetupMessage(code: string): string {
  switch (code) {
    case "ops_alert_email_missing":
      return L("警告メールの宛先（OPS_ALERT_EMAIL）が設定されていないため送信しませんでした。宛先を設定してから再度お試しください。");
    case "ops_alert_email_placeholder":
      return L("警告メールの宛先（OPS_ALERT_EMAIL）が設定例のプレースホルダーのままのため送信しませんでした。実在する宛先に設定してから再度お試しください。");
    case "mail_not_configured":
      return L("メールの送信設定（SMTP または Resend）がないため送信しませんでした。送信設定をしてから再度お試しください。");
    default:
      return L("送信の設定に問題があるため送信しませんでした。");
  }
}

function alertTestMessage(result: AlertTestResult): string {
  switch (result.kind) {
    case "sent":
      return L("試験メールを送信しました。受信箱を確認してください。");
    case "setup":
      return alertTestSetupMessage(result.code);
    case "cooldown":
      return L("試験送信は60秒に1回までです。しばらく待ってから再度お試しください。");
    case "daily_limit":
      return L("試験送信は1日10回までです。日本時間の0時以降にもう一度お試しください。");
    default:
      return L("送信できませんでした。時間をおいて再度お試しください。");
  }
}

// 本体 #2177: 運営への警告メールを、設定済みの宛先（OPS_ALERT_EMAIL）へ1通だけ試験送信する。
// 宛先アドレスは画面に出さない。「送信しました」は送信の受付までで、届いたかは受信箱で確かめる。
export function OpsAlertTestSend({ token }: { token: string }) {
  const confirm = useConfirm();
  const [sending, setSending] = useState(false);
  const [result, setResult] = useState<AlertTestResult | null>(null);

  async function send() {
    const ok = await confirm({
      title: L("設定済みの宛先へ警告メールの試験送信を1通送りますか？"),
      body: L("異常は起こさず、試験であることが分かる固定の文面を送ります。"),
      confirmLabel: L("試験送信する"),
    });
    if (!ok) return;
    setSending(true);
    setResult(null);
    try {
      await apiFetch("/v1/admin/ops/alert-test", { token, method: "POST" });
      setResult({ kind: "sent" });
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 409) {
        setResult({ kind: "setup", code: err.code });
      } else if (err instanceof ApiRequestError && err.status === 429) {
        // 1日の回数上限（本体 #2192）と60秒の間隔制限を言い分ける。
        setResult({ kind: err.code === "ops_alert_test_daily_limit" ? "daily_limit" : "cooldown" });
      } else {
        setResult({ kind: "failed" });
      }
    } finally {
      setSending(false);
    }
  }

  return (
    <div className="space-y-2" data-testid="ops-alert-test">
      <h2 className="font-semibold">{L("警告メールの試験送信")}</h2>
      <p className="text-sm">
        {L("設定済みの宛先へ、警告メールの試験送信を1通送ります。届いたかと不達通知が来ていないかは受信箱で確認してください。")}
      </p>
      <Button disabled={sending} onClick={() => void send()}>
        {sending ? L("送信中…") : L("試験送信する")}
      </Button>
      {result ? (
        <p
          role="status"
          data-result={result.kind}
          className={result.kind === "sent" ? "text-sm" : "text-sm text-destructive"}
        >
          {alertTestMessage(result)}
        </p>
      ) : null}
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

      <USExposureStatusPanel token={token} />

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
          {L("注文検索・CSV出力は米国注文のみです。CSV出力は許可リスト列のみです。出力操作は監査ログに記録されます。")}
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

      <OpsAlertTestSend token={token} />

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
          {data && <OpsMonitoringView data={data} />}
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
