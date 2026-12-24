"use client";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch } from "@/lib/api";
import { useEffect, useState } from "react";
import { form1099Text } from "@/lib/tax-calendar-text";

// US配線 A20: 税務カレンダー（義務・期限通知・根拠記録・預託記録・
// 支払い前源泉判定）。実申告・実預託はここでは実行しない。EINはfaxのみ。

type Obligation = {
  ID: string; SourceKey: string; Kind: string; Jurisdiction: string;
  DueDate: string; Route: string; DepositRequired: boolean; Status: string;
};
type Overview = {
  obligations: Obligation[];
  upcoming_count: number; overdue_count: number;
  form_1099_required: boolean; form_1099_basis: string;
};

export default function TaxCalendarAdminPage() {
  const { token } = useAuth();
  const [data, setData] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [reload, setReload] = useState(0);
  const [sourceKey, setSourceKey] = useState("");
  const [kind, setKind] = useState("eci_pe_review");
  const [jurisdiction, setJurisdiction] = useState("US");
  const [dueDate, setDueDate] = useState("");
  const [route, setRoute] = useState("internal_review");

  useEffect(() => {
    if (!token) return;
    apiFetch<Overview>("/v1/admin/tax-calendar", { token })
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
    <main className="mx-auto max-w-4xl space-y-4 p-4">
      <h1 className="text-xl font-bold">税務カレンダー（米国）</h1>
      <p className="text-sm">
        期限30日以内の未了義務を通知します（sales tax申告期限と重複通知しません）。
        EIN申請はfax経路のみ。預託・申告の実実行は運営者が行い、ここでは記録だけを残します。
      </p>
      {data ? (
        <p className="text-sm">
          30日以内 {data.upcoming_count}件 / 期限超過 {data.overdue_count}件 /
          Form 1099義務 {form1099Text(data.form_1099_required)}
        </p>
      ) : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      {message ? <p className="text-sm">{message}</p> : null}
      <Button onClick={() => act("/v1/admin/tax-calendar/deadline-check", "POST")}>期限通知を実行</Button>
      <section className="space-y-2 rounded border p-4">
        <h2 className="font-semibold">義務の追加</h2>
        <div className="flex flex-wrap gap-2">
          <Input placeholder="source_key" value={sourceKey} onChange={(e) => setSourceKey(e.target.value)} />
          <Input placeholder="kind" value={kind} onChange={(e) => setKind(e.target.value)} />
          <Input className="w-20" value={jurisdiction} onChange={(e) => setJurisdiction(e.target.value)} />
          <Input type="date" value={dueDate} onChange={(e) => setDueDate(e.target.value)} />
          <Input placeholder="route" value={route} onChange={(e) => setRoute(e.target.value)} />
          <Button onClick={() => act("/v1/admin/tax-calendar/obligations", "POST", {
            source_key: sourceKey, kind, jurisdiction, due_date: dueDate, route,
          })}>追加</Button>
        </div>
      </section>
      <ul className="space-y-2">
        {(data?.obligations ?? []).map((o) => (
          <li key={o.ID} className="flex flex-wrap items-center gap-2 rounded border p-3 text-sm">
            <span>{o.DueDate.slice(0, 10)} {o.Kind} {o.Jurisdiction} {o.Route} {o.Status}</span>
            {o.DepositRequired ? <span>預託要</span> : null}
            {o.Status === "pending" ? (
              <Button onClick={() => act(`/v1/admin/tax-calendar/obligations/${o.ID}/status`, "PUT", { status: "done" })}>
                完了にする
              </Button>
            ) : null}
          </li>
        ))}
      </ul>
    </main>
  );
}
