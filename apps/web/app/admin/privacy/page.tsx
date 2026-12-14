"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { PageLoading } from "@/components/page-loading";
import { apiFetch } from "@/lib/api";

// A21 管理画面: 権利行使請求の一覧。伝播記録・完了・拒否は
// /v1/admin/privacy-requests 配下の API で記録し、操作は
// admin_actions に残る。委託先確認は記録までで、突合完了は主張しない。
type PrivacyRequest = {
  id: string;
  user_id: string;
  kind: string;
  status: string;
  received_at: string;
  deadline: string;
};

export default function AdminPrivacyPage() {
  const { token, sessionLoading } = useAuth();
  const [requests, setRequests] = useState<PrivacyRequest[]>();
  const [error, setError] = useState("");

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
            <br />
            <span className="text-slate-400">{request.id}</span>
          </li>
        ))}
      </ul>
    </main>
  );
}
