"use client";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch } from "@/lib/api";
import { useEffect, useState } from "react";

// US配線 A18: コーチ判定マトリクス（US-07）の管理画面。未確認コーチは
// 米国向け販売不可（サーバ側でも担保）。確認結果は運営者が実確認後に
// 入力するもので、ここでは何も自動で合格にしない。

type Judgments = {
  ABC: string; IRS: string; FLSA: string; Insurance: string;
  Freelance: string; Contract: string; FinalConsent: string;
};
type Record_ = {
  Work: { Country: string; State: string; City: string };
  ResidenceCountry: string;
  TaxStatus: string;
  WithholdingSetupDone: boolean;
  Judgments: Judgments;
  FinalConsentVersion: string;
  FinalConsentAt: string;
  NYPaymentAggregateCents: number;
  NYWrittenContractDone: boolean;
  ReassessmentPending: boolean;
};
type CoachView = {
  coach_id: string;
  name: string;
  status: string;
  record: Record_;
  has_record: boolean;
  sellable: boolean;
  reasons: string[];
  payment_ready: boolean;
  payment_reasons: string[];
};

const JUDGMENT_KEYS: (keyof Judgments)[] = [
  "ABC", "IRS", "FLSA", "Insurance", "Freelance", "Contract", "FinalConsent",
];
const JUDGMENT_VALUES = ["pending", "pass", "fail", "not_applicable"];

function CoachMatrixEditor({ coach, token, onSaved }: {
  coach: CoachView; token: string; onSaved: () => void;
}) {
  const [record, setRecord] = useState<Record_>(coach.record);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  async function save() {
    setSaving(true);
    setError("");
    try {
      await apiFetch(`/v1/admin/coaching/coaches/${coach.coach_id}/matrix`, {
        method: "PUT", token,
        body: JSON.stringify({
          work_country: record.Work.Country,
          work_state: record.Work.State,
          work_city: record.Work.City,
          residence_country: record.ResidenceCountry,
          tax_status: record.TaxStatus,
          withholding_setup_done: record.WithholdingSetupDone,
          judgments: record.Judgments,
          final_consent_version: record.FinalConsentVersion,
          final_consent_at: record.FinalConsentAt.startsWith("0001")
            ? null : record.FinalConsentAt,
          ny_payment_aggregate_cents: record.NYPaymentAggregateCents,
          ny_written_contract_done: record.NYWrittenContractDone,
          reassessment_pending: record.ReassessmentPending,
        }),
      });
      onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存できませんでした");
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="space-y-3 rounded border p-4">
      <h2 className="font-semibold">
        {coach.name}（{coach.status}）
        {coach.sellable ? " 米国販売可" : " 米国販売不可"}
      </h2>
      {!coach.has_record ? <p className="text-sm">判定記録なし（未確認）</p> : null}
      {coach.reasons.length ? (
        <p className="text-sm">販売不可理由: {coach.reasons.join(", ")}</p>
      ) : null}
      {coach.payment_reasons.length ? (
        <p className="text-sm">支払い未準備理由: {coach.payment_reasons.join(", ")}</p>
      ) : null}
      <div className="grid grid-cols-2 gap-2">
        <label className="text-sm">勤務国
          <Input value={record.Work.Country} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, Country: e.target.value } })} />
        </label>
        <label className="text-sm">勤務州
          <Input value={record.Work.State} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, State: e.target.value } })} />
        </label>
        <label className="text-sm">勤務市
          <Input value={record.Work.City} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, City: e.target.value } })} />
        </label>
        <label className="text-sm">居住国
          <Input value={record.ResidenceCountry} onChange={(e) =>
            setRecord({ ...record, ResidenceCountry: e.target.value })} />
        </label>
        <label className="text-sm">税務身分
          <select className="w-full rounded border p-2" value={record.TaxStatus}
            onChange={(e) => setRecord({ ...record, TaxStatus: e.target.value })}>
            <option value="unconfirmed">unconfirmed</option>
            <option value="us_person">us_person</option>
            <option value="foreign">foreign</option>
          </select>
        </label>
        <label className="text-sm">最終同意バージョン
          <Input value={record.FinalConsentVersion} onChange={(e) =>
            setRecord({ ...record, FinalConsentVersion: e.target.value })} />
        </label>
        <label className="text-sm">最終同意日時（ISO）
          <Input value={record.FinalConsentAt.startsWith("0001") ? "" : record.FinalConsentAt}
            onChange={(e) => setRecord({ ...record, FinalConsentAt: e.target.value })} />
        </label>
        <label className="text-sm">NY支払累計（セント）
          <Input type="number" value={record.NYPaymentAggregateCents} onChange={(e) =>
            setRecord({ ...record, NYPaymentAggregateCents: Number(e.target.value) })} />
        </label>
      </div>
      <div className="grid grid-cols-2 gap-2">
        {JUDGMENT_KEYS.map((key) => (
          <label key={key} className="text-sm">{key}
            <select className="w-full rounded border p-2" value={record.Judgments[key]}
              onChange={(e) => setRecord({
                ...record,
                Judgments: { ...record.Judgments, [key]: e.target.value },
              })}>
              {JUDGMENT_VALUES.map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </label>
        ))}
      </div>
      <div className="flex flex-wrap gap-4 text-sm">
        <label>
          <input type="checkbox" checked={record.WithholdingSetupDone}
            onChange={(e) => setRecord({ ...record, WithholdingSetupDone: e.target.checked })} />
          源泉徴収体制済み
        </label>
        <label>
          <input type="checkbox" checked={record.NYWrittenContractDone}
            onChange={(e) => setRecord({ ...record, NYWrittenContractDone: e.target.checked })} />
          NY書面契約済み
        </label>
        <label>
          <input type="checkbox" checked={record.ReassessmentPending}
            onChange={(e) => setRecord({ ...record, ReassessmentPending: e.target.checked })} />
          再判定待ち
        </label>
      </div>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button onClick={save} disabled={saving}>保存</Button>
    </section>
  );
}

export default function CoachMatrixAdminPage() {
  const { token } = useAuth();
  const [coaches, setCoaches] = useState<CoachView[]>([]);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    if (!token) return;
    apiFetch<{ coaches: CoachView[] }>("/v1/admin/coaching/coach-matrix", { token })
      .then((data) => setCoaches(data.coaches))
      .catch((err) => setError(err instanceof Error ? err.message : "読み込めませんでした"));
  }, [token, reload]);

  if (!token) return <p className="p-4">ログインが必要です</p>;
  return (
    <main className="mx-auto max-w-3xl space-y-4 p-4">
      <h1 className="text-xl font-bold">コーチ判定マトリクス（米国）</h1>
      <p className="text-sm">
        未確認・判定未了のコーチは米国向けに販売できません（サーバ側でも停止）。
        勤務地を変更すると再判定待ちに戻り、販売は停止します。
      </p>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      {coaches.map((coach) => (
        <CoachMatrixEditor key={`${coach.coach_id}-${reload}`} coach={coach}
          token={token} onSaved={() => setReload((n) => n + 1)} />
      ))}
    </main>
  );
}
