"use client";

import { Button } from "@/components/ui/button";
import { useAuth } from "@/components/auth-provider";
import { DownloadCoachingText } from "@/components/coaching-messages";
import { PageLoading } from "@/components/page-loading";
import { apiFetch } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";
import { planTitleText } from "@/lib/coaching-plan";
import { systemMessageText } from "@/lib/system-message";
import type { CoachingMessage } from "@/lib/types";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";

const path = "/v1/me/coaching/contract-text-history";

type ContractSummary = { id: string; plan_title: string; ends_at: string };
type ConsultationText = { id: string; question: string; answer: string; clarify_body?: string; clarification?: string };
type ContractText = ContractSummary & { messages: CoachingMessage[]; consultations: ConsultationText[] };

function HistoryEntry({ contract, token }: { contract: ContractSummary; token: string }) {
  const [detail, setDetail] = useState<ContractText>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);

  async function open() {
    if (loading) return;
    setLoading(true);
    setError(false);
    try {
      setDetail(await apiFetch<ContractText>(`${path}/${contract.id}`, { token }));
    } catch {
      setError(true);
    } finally {
      setLoading(false);
    }
  }

  return (
    <li className="space-y-3 rounded-xl border border-white/20 bg-white/10 p-4">
      <div>
        <h2 className="font-semibold">{planTitleText(contract.plan_title)}</h2>
        <p className="text-xs text-slate-300">{formatDateTime(contract.ends_at)}</p>
      </div>
      {detail ? (
        <>
          {detail.messages.map((message) => (
            <div key={message.id} className="space-y-1 border-t border-white/15 pt-2">
              <p className="text-xs text-slate-300">{message.sender_role === "coach" ? L("コーチ") : message.sender_role === "guardian" ? L("保護者") : L("選手")} · {formatDateTime(message.created_at)}</p>
              {message.body ? <p className="whitespace-pre-wrap break-words text-sm">{systemMessageText(message.body, message.system_kind) ?? message.body}</p> : null}
              {message.menu ? (
                <div className="space-y-1 whitespace-pre-wrap break-words text-sm">
                  <p className="font-semibold">{message.menu.title}</p>
                  <p>{message.menu.period}</p>
                  <p>{message.menu.note}</p>
                  <ul>{message.menu.days.map((day, i) => <li key={i}>{day.day} {day.content}</li>)}</ul>
                </div>
              ) : null}
            </div>
          ))}
          {detail.consultations.map((c) => (
            <div key={c.id} className="space-y-1 whitespace-pre-wrap break-words border-t border-white/15 pt-2 text-sm">
              <h3 className="font-semibold">{L("追加相談")}</h3>
              <p>{c.question}</p>
              <p>{c.answer}</p>
              {c.clarify_body ? <p>{c.clarify_body}</p> : null}
              {c.clarification ? <p>{c.clarification}</p> : null}
            </div>
          ))}
          <DownloadCoachingText id={contract.id} exportPath={`${path}/${contract.id}?format=text`} token={token} />
        </>
      ) : <Button type="button" variant="secondary" disabled={loading} onClick={() => void open()}>{L("文章を表示")}</Button>}
      {error ? <p role="alert" className="text-sm text-red-400">{L("読み込みに失敗しました")}</p> : null}
    </li>
  );
}

export default function ContractTextHistoryPage() {
  const { token, session, loading } = useAuth();
  const router = useRouter();
  const [result, setResult] = useState<{ token: string; contracts: ContractSummary[] | null }>();

  useEffect(() => {
    if (!loading && !session) router.replace("/login?next=%2Fme%2Fcoaching%2Fcontract-text-history");
  }, [loading, router, session]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ contracts: ContractSummary[] }>(path, { token })
      .then((data) => { if (!cancelled) setResult({ token, contracts: data.contracts }); })
      .catch(() => { if (!cancelled) setResult({ token, contracts: null }); });
    return () => { cancelled = true; };
  }, [token]);

  if (!token || result?.token !== token) return <PageLoading screen label={L("読み込み中...")} />;
  const { contracts } = result;
  if (!contracts) return <p role="alert" className="text-sm text-red-400">{L("読み込みに失敗しました")}</p>;
  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <h1 className="text-2xl font-bold">{L("退会したコーチとの文章の履歴")}</h1>
      {contracts.length ? (
        <ul className="space-y-3">{contracts.map((contract) => <HistoryEntry key={contract.id} contract={contract} token={token} />)}</ul>
      ) : <p className="text-sm text-slate-300">{L("表示できる文章の履歴はありません。")}</p>}
    </div>
  );
}
