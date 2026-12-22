"use client";

import { apiFetch } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { useEffect, useState } from "react";

// 運営：同じコーチの過去の回答とよく似た回答の記録（#2185）。
// 記録だけで、返却・報酬は止めていない。使い回しかどうかは運営者が回答を開いて判断する。
type Similarity = { request_id: string; similar_request_id: string | null; coach_id: string | null; coach_name: string; plan: string; score: number; compared: number; detected_at: string };
type Data = { similarities: Similarity[]; threshold: number; min_chars: number; window: number };

export function AnswerSimilarityList({ token }: { token: string }) {
  const [data, setData] = useState<Data | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let cancelled = false;
    apiFetch<Data>("/v1/admin/coaching/answer-similarities", { token })
      .then(d => { if (!cancelled) setData(d); })
      .catch(() => { if (!cancelled) setError("回答の類似の記録を読み込めませんでした"); });
    return () => { cancelled = true; };
  }, [token]);
  if (error) return <p role="alert" className="text-red-400">{error}</p>;
  if (!data) return null;
  return <section aria-label="回答の類似の記録" className="space-y-3">
    <h1 className="text-lg font-bold">回答の類似の記録</h1>
    <p className="text-sm">同じコーチの直近{data.window}件の返却済み回答と比べ、似ている度合いが{Math.round(data.threshold * 100)}%以上の回答を記録しています（記号・空白を除いて{data.min_chars}文字未満の回答は比べません）。返却・報酬は止めていません。使い回しかどうかは、両方の回答を開いて判断してください。</p>
    {data.similarities.length === 0 ? <p className="text-sm">記録はありません</p> : null}
    <ul className="space-y-2">{data.similarities.map(s => <li key={s.request_id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
      <p>{s.coach_name || "名前なし"} · {s.plan === "premium" ? "プレミアム" : "スタンダード"} · 似ている度合い {Math.round(s.score * 100)}%（{s.compared}件と比較）· {formatDateTime(s.detected_at)}</p>
      <p className="break-all text-xs">回答した依頼：{s.request_id}</p>
      <p className="break-all text-xs">よく似ていた依頼：{s.similar_request_id ?? "削除済み"}</p>
      <p className="break-all text-xs">コーチ：{s.coach_id ?? "退会済み"}</p>
    </li>)}</ul>
  </section>;
}
