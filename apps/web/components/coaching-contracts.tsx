"use client";
import { L } from "@/lib/i18n";

import { availabilityDateLabel } from "@/lib/coach-availability";
import { PlanIncludesList } from "@/components/coaching-plans";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import {
  contractConsentItems,
  contractPeriodLabel,
  contractStatusLabel,
  planDescriptionText,
  planDurationLabel,
  planKindLabels,
  planPriceText,
  planTitleText,
  type ContractConsentKey,
} from "@/lib/coaching-plan";
import { formatDateTime } from "@/lib/format";
import type { CoachingContract } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

// パーソナル指導の申し込み。同意のチェック、申し込みの中身、コーチ画面の「申し込み・期間中」。

export type ContractConsents = Record<ContractConsentKey, boolean>;
export const noConsents: ContractConsents = { agree_report: false, agree_detection: false };

// ContractConsentChecks は、契約を始めるときの2つの同意。最初はどちらもチェックしない。
export function ContractConsentChecks({
  value,
  onChange,
  errors,
}: {
  value: ContractConsents;
  onChange: (v: ContractConsents) => void;
  errors?: Record<string, string>;
}) {
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-semibold">{L("やりとりについての同意")}</legend>
      {(Object.keys(contractConsentItems) as ContractConsentKey[]).map((key) => (
        <div key={key}>
          <label className="flex items-start gap-2 text-sm text-slate-100">
            <input
              type="checkbox"
              className="mt-1 size-4 shrink-0"
              checked={value[key]}
              onChange={(e) => onChange({ ...value, [key]: e.target.checked })}
            />
            <span>{contractConsentItems[key]}</span>
          </label>
          {errors?.[key] ? <p className="text-sm text-red-400">{errors[key]}</p> : null}
        </div>
      ))}
    </fieldset>
  );
}

// ContractDetails は、申し込みの中身（プランと、利用者が書いたこと）。
export function ContractDetails({ contract, forAthlete = false }: { contract: CoachingContract; forAthlete?: boolean }) {
  return (
    <dl className="space-y-1.5 text-sm">
      <div>
        <dt className="text-xs text-slate-300">{L("プラン")}</dt>
        <dd className="text-slate-100">
          {forAthlete ? planTitleText(contract.plan_title) : contract.plan_title}{L("（")}{planKindLabels[contract.plan_kind]} · {planDurationLabel(contract.plan_kind, contract.duration_days)} ·{" "}
          {planPriceText(contract.price_yen, forAthlete)}{L("）")}<PlanIncludesList plan={contract} forAthlete={forAthlete} />
        </dd>
      </div>
      {(forAthlete ? planDescriptionText(contract.plan_description) : contract.plan_description) ? <div>
        <dt className="text-xs text-slate-300">{L("申し込み時のサービス内容")}</dt>
        <dd className="whitespace-pre-wrap text-slate-100">{forAthlete ? planDescriptionText(contract.plan_description) : contract.plan_description}</dd>
      </div> : null}
      <div>
        <dt className="text-xs text-slate-300">{L("種目")}</dt>
        <dd className="text-slate-100">{coachEventLabels[contract.event]}</dd>
      </div>
      {contract.preferred_dates?.length ? <div>
        <dt className="text-xs text-slate-300">{L("希望日（未確定）")}</dt>
        <dd className="text-slate-100">{contract.preferred_dates.map(availabilityDateLabel).join(L("、"))}</dd>
        <dd className="text-xs text-slate-300">{L("日程はメッセージで相談して決めます。")}</dd>
      </div> : null}
      <div>
        <dt className="text-xs text-slate-300">{L("目標")}</dt>
        <dd className="whitespace-pre-wrap text-slate-100">{contract.goal}</dd>
      </div>
      <div>
        <dt className="text-xs text-slate-300">{L("いまの記録")}</dt>
        <dd className="whitespace-pre-wrap text-slate-100">{contract.current_record}</dd>
      </div>
      <div>
        <dt className="text-xs text-slate-300">{L("相談したいこと")}</dt>
        <dd className="whitespace-pre-wrap text-slate-100">{contract.message}</dd>
      </div>
    </dl>
  );
}

// contractPeriod は、期間中・終わったものの期間の表示。
export function contractPeriod(c: CoachingContract): string {
  return contractPeriodLabel(c, new Date());
}

function ApplicationCard({ contract, token, onDone }: { contract: CoachingContract; token: string | null; onDone: () => void }) {
  const [consents, setConsents] = useState<ContractConsents>(noConsents);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  async function answer(action: "accept" | "decline") {
    if (action === "decline" && !confirm(L("この申し込みを断りますか？"))) return;
    if (!acquire()) return;
    setError("");
    setFields({});
    try {
      await apiFetch(`/v1/coach/contracts/${contract.id}/${action}`, {
        method: "POST",
        token,
        body: action === "accept" ? JSON.stringify(consents) : undefined,
      });
      onDone();
    } catch (err) {
      if (err instanceof ApiRequestError && err.fields) setFields(err.fields);
      else setError(err instanceof ApiRequestError ? err.message : L("送信に失敗しました"));
    } finally {
      release();
    }
  }

  return (
    <li className="space-y-3 rounded-xl border border-blue-400/40 bg-blue-500/15 p-3">
      <div className="flex items-center justify-between gap-2">
        <p className="font-semibold text-white">{L("選手")}</p>
        {contract.minor ? <span className="rounded-full bg-amber-500/30 px-2 py-0.5 text-xs text-pure-white">{L("18歳未満")}</span> : null}
      </div>
      <ContractDetails contract={contract} />
      <p className="text-sm font-semibold text-white">{L("{v0}までに返事をしてください", { v0: formatDateTime(contract.respond_by) })}</p>
      {contract.minor ? (
        <p className="text-xs text-slate-200">{L("18歳未満の人です。引き受けたあと、保護者が72時間以内にこの申し込みに同意すると始まります。保護者もやりとりに参加します。")}</p>
      ) : null}
      <ContractConsentChecks value={consents} onChange={setConsents} errors={fields} />
      <div className="flex gap-2">
        <Button
          type="button"
          className="flex-1"
          disabled={pending || !consents.agree_report || !consents.agree_detection}
          onClick={() => void answer("accept")}
        >{L("引き受ける")}</Button>
        <button
          type="button"
          disabled={pending}
          onClick={() => void answer("decline")}
          className="min-h-11 flex-1 rounded-md border border-white/25 bg-white/10 px-4 text-sm font-semibold text-slate-100 transition active:scale-[0.98] disabled:opacity-50"
        >{L("断る")}</button>
      </div>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </li>
  );
}

// CoachContractsSection は、コーチ画面の「パーソナル指導の申し込み」と「期間中」。
export function CoachContractsSection({ token }: { token: string | null }) {
  const [contracts, setContracts] = useState<CoachingContract[] | null>(null);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);

  const fetchContracts = useCallback(
    () => apiFetch<{ contracts: CoachingContract[] }>("/v1/coach/contracts", { token }),
    [token],
  );

  useEffect(() => {
    let cancelled = false;
    fetchContracts()
      .then((d) => {
        if (!cancelled) setContracts(d.contracts);
      })
      .catch(() => {
        if (!cancelled) setError(L("申し込みを読み込めませんでした"));
      });
    return () => {
      cancelled = true;
    };
  }, [fetchContracts, reload]);

  if (!contracts) return error ? <p className="text-sm text-red-400">{error}</p> : null;

  const applied = contracts.filter((c) => c.status === "applied");
  const active = contracts.filter((c) => c.status === "accepted" || c.status === "active" || c.status === "suspended");

  return (
    <>
      <section className="space-y-2">
        <h2 className="font-bold">{L("パーソナル指導の申し込み")}</h2>
        {applied.length === 0 ? <p className="text-sm text-slate-300">{L("いま届いている申し込みはありません")}</p> : null}
        <ul className="space-y-2">
          {applied.map((c) => (
            <ApplicationCard key={c.id} contract={c} token={token} onDone={() => setReload((n) => n + 1)} />
          ))}
        </ul>
      </section>
      <section className="space-y-2">
        <h2 className="font-bold">{L("パーソナル指導の期間中")}</h2>
        {active.length === 0 ? <p className="text-sm text-slate-300">{L("期間中の人はいません")}</p> : null}
        <ul className="space-y-2">
          {active.map((c) => (
            <li key={c.id}>
              <Link
                href={`/coaching/personal/${c.id}`}
                className="block space-y-0.5 rounded-xl border border-white/20 glass bg-white/10 p-3"
              >
                <span className="block text-sm font-semibold text-white">{L("選手") + " · " + c.plan_title}</span>
                <span className="block text-xs text-slate-300">
                  {c.status === "active" ? contractPeriod(c) : contractStatusLabel(c)}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      </section>
    </>
  );
}

