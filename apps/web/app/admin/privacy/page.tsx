"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { useConfirm } from "@/components/confirm-dialog";
import { PageLoading } from "@/components/page-loading";
import { Button } from "@/components/ui/button";
import { apiErrorText, apiFetch } from "@/lib/api";
import { useActionLock } from "@/lib/use-action-lock";

type PrivacyRequest = {
  id: string;
  user_id: string;
  kind: string;
  status: string;
  received_at: string;
  deadline: string;
  extended?: boolean;
};

export default function AdminPrivacyPage() {
  const { token, sessionLoading } = useAuth();
  const [requests, setRequests] = useState<PrivacyRequest[]>();
  const [error, setError] = useState("");
  const confirmDialog = useConfirm();
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!token) return;
    const controller = new AbortController();
    apiFetch<{ requests: PrivacyRequest[] }>("/v1/admin/privacy-requests", {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setRequests(res.requests);
      },
      () => {
        if (!controller.signal.aborted) setError("プライバシー請求を読み込めませんでした");
      },
    );
    return () => controller.abort();
  }, [token]);

  async function act(request: PrivacyRequest, action: "processing" | "extend") {
    const title = action === "processing" ? "対応中にしますか？" : "期限を90日に延長しますか？";
    if (!(await confirmDialog({ title, confirmLabel: "実行する" })) || !acquire()) return;
    setError("");
    try {
      const updated = await apiFetch<PrivacyRequest>(`/v1/admin/privacy-requests/${request.id}/${action}`, {
        token,
        method: "POST",
      });
      setRequests((prev) => prev?.map((item) => item.id === updated.id ? { ...item, ...updated } : item));
    } catch (err) {
      setError(apiErrorText(err, "操作できませんでした"));
    } finally {
      release();
    }
  }

  if (sessionLoading || !token || (!requests && !error)) {
    return <PageLoading label="読み込み中..." />;
  }
  return (
    <main className="mx-auto w-full max-w-2xl px-4 py-6">
      <h1 className="text-xl font-bold text-slate-100">プライバシー請求の管理</h1>
      <p className="mt-2 text-sm text-slate-300">
        税務証拠・取引記録は7年保持で削除対象外です。委託先への削除確認は伝播記録に残します。
      </p>
      {error ? <p role="alert" className="mt-4 text-sm text-red-300">{error}</p> : null}
      <ul className="mt-4 space-y-2 text-sm text-slate-200">
        {(requests ?? []).map((request) => (
          <li key={request.id} className="rounded-md border border-white/15 px-3 py-2">
            {request.kind} / {request.status} / 受付 {request.received_at} / 期限 {request.deadline}
            {request.extended ? " / 延長済み" : ""}
            <br />
            <span className="text-slate-400">{request.id}</span>
            <div className="mt-2 flex flex-wrap gap-2">
              {request.status === "received" ? (
                <Button type="button" variant="secondary" disabled={pending} onClick={() => void act(request, "processing")}>
                  対応中にする
                </Button>
              ) : null}
              {(request.status === "received" || request.status === "processing") && !request.extended ? (
                <Button type="button" variant="secondary" disabled={pending} onClick={() => void act(request, "extend")}>
                  期限を90日に延長する
                </Button>
              ) : null}
            </div>
          </li>
        ))}
      </ul>
    </main>
  );
}
