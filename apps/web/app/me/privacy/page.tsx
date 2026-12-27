"use client";

import { validateLength } from "@/lib/validate-length";
import { Textarea } from "@/components/ui/textarea";
import { useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";
import { useAuth } from "@/components/auth-provider";
import { PageLoading } from "@/components/page-loading";
import { Button } from "@/components/ui/button";
import { apiErrorText, apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";
import { formatDateTime } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";

// A21: 権利行使（開示・訂正・削除）の受付画面と販促メール配信停止。
// 税務証拠・取引記録は7年保持で削除対象外であることを画面でも示す。
type PrivacyRequest = { id: string; kind: string; status: string; received_at: string; deadline?: string; extended?: boolean; appeal_received_at?: string | null };

function kindLabel(kind: string) {
  switch (kind) {
    case "access": return L("開示");
    case "correction": return L("訂正");
    case "deletion": return L("削除");
    default: return kind;
  }
}

function statusLabel(status: string) {
  switch (status) {
    case "received": return L("受付済み");
    case "processing": return L("対応中");
    case "completed": return L("完了");
    case "denied": return L("却下");
    case "appealed": return L("異議受付済み");
    default: return status;
  }
}

export default function PrivacyPage() {
  const { session, token, sessionLoading } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (!sessionLoading && !session) router.replace("/login?next=/me/privacy");
  }, [router, session, sessionLoading]);

  if (sessionLoading || !session || !token) return <PageLoading label={L("読み込み中...")} />;
  return <PrivacySettings token={token} />;
}

function PrivacySettings({ token }: { token: string }) {
  const [kind, setKind] = useState("access");
  const [detail, setDetail] = useState("");
  const [requests, setRequests] = useState<PrivacyRequest[]>([]);
  const [optedOut, setOptedOut] = useState<boolean>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [error, setError] = useState("");
  const [done, setDone] = useState(false);
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    const controller = new AbortController();
    // 読込失敗を「請求なし・配信中」と同じ表示にしない（M-13）。
    apiFetch<{ requests: PrivacyRequest[] }>("/v1/me/privacy-requests", {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setRequests(res.requests);
      },
      () => {
        if (!controller.signal.aborted) setLoadError(L("読み込めませんでした。表示が実態と違うことがあるので、もう一度読み込んでください。"));
      },
    );
    apiFetch<{ opted_out: boolean }>("/v1/me/promotional-email", {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setOptedOut(res.opted_out);
      },
      () => {
        if (!controller.signal.aborted) setLoadError(L("読み込めませんでした。表示が実態と違うことがあるので、もう一度読み込んでください。"));
      },
    );
    return () => controller.abort();
  }, [token, reload]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!acquire()) return;
    setError("");
    setDone(false);
    try {
      const created = await apiFetch<PrivacyRequest>("/v1/me/privacy-requests", {
        token,
        method: "POST",
        body: JSON.stringify({ kind, detail }),
      });
      setRequests((prev) => [created, ...prev]);
      setDetail("");
      setDone(true);
    } catch (err) {
      setError(apiErrorText(err, L("請求を受け付けられませんでした")));
    } finally {
      release();
    }
  }

  async function appeal(request: PrivacyRequest) {
    if (!acquire()) return;
    setError("");
    try {
      const updated = await apiFetch<PrivacyRequest>(`/v1/me/privacy-requests/${request.id}/appeal`, { token, method: "POST" });
      setRequests((prev) => prev.map((item) => item.id === updated.id ? updated : item));
    } catch (err) {
      setError(apiErrorText(err, L("異議を申し立てられませんでした")));
    } finally {
      release();
    }
  }

  async function optOut() {
    if (!acquire()) return;
    setError("");
    try {
      await apiFetch("/v1/me/promotional-email/opt-out", { token, method: "POST" });
      setOptedOut(true);
    } catch (err) {
      setError(apiErrorText(err, L("配信停止を受け付けられませんでした")));
    } finally {
      release();
    }
  }

  return (
    <main className="mx-auto w-full max-w-xl px-4 py-6">
      <h1 className="text-xl font-bold text-slate-100">{L("プライバシーの請求")}</h1>
      <p className="mt-2 text-sm text-slate-300">
        {L("開示・訂正・削除の請求を受け付けます。注文・決済・返金・報酬などの取引記録は税務証拠として7年間保持し、削除の対象外です。")}
      </p>
      <form onSubmitCapture={validateLength} onSubmit={submit} className="mt-4 space-y-3">
        <label className="block text-sm text-slate-200">
          {L("請求の種類")}
          <select
            value={kind}
            onChange={(event) => setKind(event.target.value)}
            className="mt-1 block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2"
          >
            <option value="access">{L("開示")}</option>
            <option value="correction">{L("訂正")}</option>
            <option value="deletion">{L("削除")}</option>
          </select>
        </label>
        <label className="block text-sm text-slate-200">
          {L("詳しい内容（任意）")}
          <Textarea
            value={detail}
            onChange={(event) => setDetail(event.target.value)}
            charLimit={2000}
            className="mt-1 block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2"
            rows={4}
          />
        </label>
        {error ? <p role="alert" className="text-sm text-red-300">{error}</p> : null}
        {done ? <p className="text-sm text-emerald-300">{L("請求を受け付けました")}</p> : null}
        <Button type="submit" disabled={pending}>{L("送信")}</Button>
      </form>
      {requests.length > 0 ? (
        <ul className="mt-6 space-y-2 text-sm text-slate-300">
          {requests.map((request) => (
            <li key={request.id} className="flex flex-wrap items-center gap-2">
              <span>{kindLabel(request.kind)} / {statusLabel(request.status)} / {formatDateTime(request.received_at)}{request.extended ? ` / ${L("期限延長済み")}` : ""}{request.deadline ? ` / ${L("回答期限")} ${formatDateTime(request.deadline)}` : ""}</span>
              {request.status === "denied" && !request.appeal_received_at ? (
                <Button type="button" variant="secondary" disabled={pending} onClick={() => void appeal(request)}>
                  {L("異議を申し立てる")}
                </Button>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {loadError ? (
        <div className="mt-6 space-y-2">
          <p role="alert" className="text-sm text-red-300">{loadError}</p>
          <Button type="button" variant="secondary" onClick={() => { setLoadError(""); setReload((n) => n + 1); }}>
            {L("もう一度読み込む")}
          </Button>
        </div>
      ) : null}
      <section className="mt-8">
        <h2 className="text-base font-bold text-slate-100">{L("販促メール")}</h2>
        {optedOut ? (
          <p className="mt-2 text-sm text-slate-300">{L("販促メールは配信停止中です")}</p>
        ) : (
          <>
            {optedOut === undefined && !loadError ? (
              <p className="mt-2 text-sm text-slate-300">{L("読み込み中...")}</p>
            ) : null}
            {/* 状態を読めなくても配信停止の受付自体は冪等なので止めない。 */}
            <Button type="button" disabled={pending} onClick={optOut} className="mt-2">
              {L("販促メールの配信を停止する")}
            </Button>
          </>
        )}
      </section>
    </main>
  );
}
