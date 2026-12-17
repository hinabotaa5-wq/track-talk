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
  NYAutomaticCents?: number;
  NYEffectiveCents?: number;
  NYAggregateUnverifiable?: boolean;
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
const judgmentValueLabels: Record<string, string> = {
  pending: "判定待ち", pass: "合格", fail: "不合格", not_applicable: "対象外",
};
const taxStatusLabels: Record<string, string> = {
  unconfirmed: "未確認", us_person: "米国人", foreign: "外国人",
};
const coachStatusLabels: Record<string, string> = {
  approved: "承認済み", suspended: "停止中", ended: "登録終了", withdrawn: "やめた",
  pending: "審査中", rejected: "見送り",
};
// 理由コードはサーバの判定結果。画面では日本語で出す（本体 #1812）。
const reasonLabels: Record<string, string> = {
  work_location_unconfirmed: "勤務地が未確認",
  california_work_not_allowed: "カリフォルニア勤務は販売不可",
  reassessment_pending: "再判定待ち",
  tax_status_unconfirmed: "税務身分が未確認",
  final_consent_incomplete: "最終同意が未完了",
  ny_aggregate_unverifiable: "NYの実支払いを換算できません",
  ny_written_contract_required: "NY書面契約が必要",
  withholding_setup_incomplete: "源泉徴収体制が未構築",
};
function reasonLabel(code: string) {
  if (reasonLabels[code]) return reasonLabels[code];
  const m = code.match(/^(.+)_(fail|pending)$/);
  if (m) return `${m[1].toUpperCase()}判定が${m[2] === "fail" ? "不合格" : "未了"}`;
  return code;
}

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
        {coach.name}（{coachStatusLabels[coach.status] ?? coach.status}）
        {coach.sellable ? " 米国販売可" : " 米国販売不可"}
      </h2>
      {!coach.has_record ? <p className="text-sm">判定記録なし（未確認）</p> : null}
      {coach.reasons.length ? (
        <p className="text-sm">販売不可理由: {coach.reasons.map(reasonLabel).join("、")}</p>
      ) : null}
      <p className="text-sm">{coach.payment_ready ? "支払い準備完了" : "支払い準備未完了"}</p>
      {coach.payment_reasons.length ? (
        <p className="text-sm">支払い未準備理由: {coach.payment_reasons.map(reasonLabel).join("、")}</p>
      ) : null}
      <div className="grid grid-cols-2 gap-2">
        <label className="text-sm">勤務国
          <Input name="work_country" value={record.Work.Country} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, Country: e.target.value } })} />
        </label>
        <label className="text-sm">勤務州
          <Input name="work_state" value={record.Work.State} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, State: e.target.value } })} />
        </label>
        <label className="text-sm">勤務市
          <Input name="work_city" value={record.Work.City} onChange={(e) =>
            setRecord({ ...record, Work: { ...record.Work, City: e.target.value } })} />
        </label>
        <label className="text-sm">居住国
          <Input name="residence_country" value={record.ResidenceCountry} onChange={(e) =>
            setRecord({ ...record, ResidenceCountry: e.target.value })} />
        </label>
        <label className="text-sm">税務身分
          <select name="tax_status" className="w-full rounded border p-2" value={record.TaxStatus}
            onChange={(e) => setRecord({ ...record, TaxStatus: e.target.value })}>
            <option value="unconfirmed">{taxStatusLabels.unconfirmed}</option>
            <option value="us_person">{taxStatusLabels.us_person}</option>
            <option value="foreign">{taxStatusLabels.foreign}</option>
          </select>
        </label>
        <label className="text-sm">最終同意バージョン
          <Input name="final_consent_version" value={record.FinalConsentVersion} onChange={(e) =>
            setRecord({ ...record, FinalConsentVersion: e.target.value })} />
        </label>
        <label className="text-sm">最終同意日時（ISO）
          <Input name="final_consent_at" value={record.FinalConsentAt.startsWith("0001") ? "" : record.FinalConsentAt}
            onChange={(e) => setRecord({ ...record, FinalConsentAt: e.target.value })} />
        </label>
        <label className="text-sm">NY支払累計（セント）・手入力下限
          <Input name="ny_payment_aggregate_cents" type="number" value={record.NYPaymentAggregateCents} onChange={(e) =>
            setRecord({ ...record, NYPaymentAggregateCents: Number(e.target.value) })} />
        </label>
      </div>
      {record.Work.Country === "US" && record.Work.State === "NY" && record.NYAutomaticCents !== undefined ? (
        <p className="text-sm">{record.NYAggregateUnverifiable
          ? "実支払いを換算できません。支払日のTTMを確認してください。"
          : `直近120日の実支払い ${record.NYAutomaticCents} セント・有効合算 ${Math.max(record.NYAutomaticCents, record.NYPaymentAggregateCents)} セント`}</p>
      ) : null}
      <div className="grid grid-cols-2 gap-2">
        {JUDGMENT_KEYS.map((key) => (
          <label key={key} className="text-sm">{key}
            <select name={`judgment_${key}`} className="w-full rounded border p-2" value={record.Judgments[key]}
              onChange={(e) => setRecord({
                ...record,
                Judgments: { ...record.Judgments, [key]: e.target.value },
              })}>
              {JUDGMENT_VALUES.map((v) => <option key={v} value={v}>{judgmentValueLabels[v] ?? v}</option>)}
            </select>
          </label>
        ))}
      </div>
      <div className="flex flex-wrap gap-4 text-sm">
        <label>
          <input type="checkbox" name="withholding_setup_done" checked={record.WithholdingSetupDone}
            onChange={(e) => setRecord({ ...record, WithholdingSetupDone: e.target.checked })} />
          源泉徴収体制済み
        </label>
        <label>
          <input type="checkbox" name="ny_written_contract_done" checked={record.NYWrittenContractDone}
            onChange={(e) => setRecord({ ...record, NYWrittenContractDone: e.target.checked })} />
          NY書面契約済み
        </label>
        <label>
          <input type="checkbox" name="reassessment_pending" checked={record.ReassessmentPending}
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
