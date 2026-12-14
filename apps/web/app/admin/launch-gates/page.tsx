"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { PageLoading } from "@/components/page-loading";
import { apiFetch } from "@/lib/api";

// A23 管理画面: 米国開放ゲートの状態確認。充足は根拠付き記録のみで、
// 未入力・未知値は販売不可（fail-closed）。開放判定自体は行わない。
type Gate = { gate: string; status: string; satisfied: boolean; evidence: string };
type LaunchGates = {
  gates: Gate[];
  unsatisfied: string[];
  us_purchase_enabled: boolean;
  tier1_stopped: boolean;
  tier1_known: boolean;
  can_sell: boolean;
};

export default function AdminLaunchGatesPage() {
  const { token, sessionLoading } = useAuth();
  const [data, setData] = useState<LaunchGates>();
  const [error, setError] = useState("");

  useEffect(() => {
    if (!token) return;
    const controller = new AbortController();
    apiFetch<LaunchGates>("/v1/admin/launch-gates", {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setData(res);
      },
      () => {
        if (!controller.signal.aborted) setError("開放ゲートを読み込めませんでした");
      },
    );
    return () => controller.abort();
  }, [token]);

  if (sessionLoading || !token || (!data && !error)) {
    return <PageLoading label="読み込み中..." />;
  }
  return (
    <main className="mx-auto w-full max-w-2xl px-4 py-6">
      <h1 className="text-xl font-bold text-slate-100">米国開放ゲート</h1>
      {error ? <p role="alert" className="mt-4 text-sm text-red-300">{error}</p> : null}
      {data ? (
        <>
          <p className="mt-2 text-sm text-slate-300">
            購入スイッチ: {data.us_purchase_enabled ? "ON" : "OFF"} / Tier1停止:{" "}
            {data.tier1_known ? (data.tier1_stopped ? "停止中" : "なし") : "未記録"} / 販売可否:{" "}
            {data.can_sell ? "販売可" : "販売不可"}
          </p>
          <ul className="mt-4 space-y-2 text-sm text-slate-200">
            {data.gates.map((gate) => (
              <li key={gate.gate} className="rounded-md border border-white/15 px-3 py-2">
                {gate.gate} / {gate.status} / {gate.satisfied ? "充足" : "未充足"}
                {gate.evidence ? <><br /><span className="text-slate-400">{gate.evidence}</span></> : null}
              </li>
            ))}
          </ul>
        </>
      ) : null}
    </main>
  );
}
