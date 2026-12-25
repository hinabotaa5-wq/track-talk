"use client";

import { validateLength } from "@/lib/validate-length";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime, formatYen } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import { useCallback, useEffect, useState } from "react";

// 運営：チャージバック（引戻し）のコーチ起因判定・異議への回答・取消（本体 #1982）。
// 判定できるのは lost（引戻し確定）で円建ての添削・追加質問の支払いだけ。判定から7日間と異議の回答待ちの間は差し引かない。
type Dispute = { dispute_id: string; payment_intent_id: string; amount_minor: number; currency: string; status: string; reason: string; created_at: string };
export type AdminDetermination = {
  id: string; dispute_id: string; coach_id: string | null; responsible: boolean; reason: string;
  dispute_yen: number; offset_yen: number; created_at: string; hold_until: string | null;
  objection: string | null; objected_at: string | null; resolved_at: string | null; resolution: string | null;
  reversed_at: string | null; reversal_reason: string | null; state: "hold" | "objection" | "active" | "reversed";
};
type Data = { disputes: Dispute[]; determinations: AdminDetermination[] };

const disputeStatusLabels: Record<string, string> = { lost: "引戻し確定（lost）", won: "代金が戻った（won）", needs_response: "対応待ち", under_review: "審査中", warning_needs_response: "警告・対応待ち", charge_refunded: "返金済み" };
const stateLabels: Record<AdminDetermination["state"], string> = { hold: "猶予中（通知から7日）", objection: "異議の回答待ち（差引き停止）", active: "差引きの対象", reversed: "取消済み" };

function amountLabel(d: Dispute) {
  return d.currency.toUpperCase() === "JPY" ? formatYen(d.amount_minor) : `${(d.amount_minor / 100).toFixed(2)} ${d.currency.toUpperCase()}`;
}

export function AdminChargebackDeterminations({ token }: { token: string | null }) {
  const [data, setData] = useState<Data | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [responsible, setResponsible] = useState<Record<string, "yes" | "no">>({});
  const [texts, setTexts] = useState<Record<string, string>>({});
  const { pending, acquire, release } = useActionLock();
  const confirmDialog = useConfirm();
  const load = useCallback(async () => setData(await apiFetch<Data>("/v1/admin/coaching/fraud/disputes", { token })), [token]);
  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<Data>("/v1/admin/coaching/fraud/disputes", { token }).then(d => { if (!cancelled) setData(d); }).catch(() => { if (!cancelled) setError("チャージバックを読み込めませんでした"); });
    return () => { cancelled = true; };
  }, [token]);

  async function post(path: string, body: unknown, done: string) {
    if (!acquire()) return;
    setError(""); setMessage("");
    try {
      await apiFetch(path, { method: "POST", token, body: JSON.stringify(body) });
      setMessage(done); await load();
    } catch (err) { setError(err instanceof ApiRequestError ? err.message : "処理できませんでした"); }
    finally { release(); }
  }

  // 異議対応で使う記録（返却・閲覧・支払い）を JSON で保存する（#2186）。外部へは送らない。
  async function exportEvidence(d: Dispute) {
    if (!acquire()) return;
    setError(""); setMessage("");
    try {
      const pack = await apiFetch<unknown>(`/v1/admin/coaching/fraud/disputes/${encodeURIComponent(d.dispute_id)}/evidence-pack`, { token });
      const url = URL.createObjectURL(new Blob([JSON.stringify(pack, null, 2)], { type: "application/json" }));
      const a = document.createElement("a");
      a.href = url;
      a.download = `evidence-${d.dispute_id}.json`;
      a.click();
      URL.revokeObjectURL(url);
      setMessage("証拠の記録を保存しました");
    } catch (err) { setError(err instanceof ApiRequestError ? err.message : "証拠の記録を取り出せませんでした"); }
    finally { release(); }
  }

  async function determine(d: Dispute) {
    const choice = responsible[d.dispute_id];
    const reason = (texts[`d:${d.dispute_id}`] ?? "").trim();
    if (!choice || !reason) { setError("コーチ起因かどうかと判断理由を入力してください"); return; }
    const ok = await confirmDialog({ title: "判定を記録しますか？", body: choice === "yes" ? "コーチ起因として、引戻し額の割合で報酬を差し引きます。コーチへ通知し、7日間は差し引きません。" : "コーチ起因でない判定を記録します。報酬は差し引きません。", confirmLabel: "判定を記録する" });
    if (!ok) return;
    await post(`/v1/admin/coaching/fraud/disputes/${d.dispute_id}/determination`, { responsible: choice === "yes", reason }, "判定を記録しました");
  }

  async function answer(d: AdminDetermination, kind: "resolve-objection" | "reverse") {
    const key = `${kind}:${d.id}`;
    const reason = (texts[key] ?? "").trim();
    if (!reason) { setError("回答・取消の理由を入力してください"); return; }
    const ok = await confirmDialog(kind === "reverse"
      ? { title: "判定を取り消しますか？", body: "未適用の差引きは取り消し、差し引き済みの分は次の支払いで戻します。コーチへ通知します。", confirmLabel: "取り消す" }
      : { title: "判定を維持しますか？", body: "異議を解決として記録し、差引きを再開します。コーチへ通知します。", confirmLabel: "維持する" });
    if (!ok) return;
    await post(`/v1/admin/coaching/fraud/disputes/${d.dispute_id}/determination/${kind}`, { reason }, kind === "reverse" ? "判定を取り消しました" : "異議に回答しました");
  }

  if (!data) return error ? <p role="alert" className="text-red-400">{error}</p> : null;
  const disputes = data.disputes ?? [];
  const determinations = data.determinations ?? [];
  return <section aria-label="チャージバックの判定" className="space-y-3">
    <h2 className="font-bold">チャージバックの判定</h2>
    <p className="text-sm">引戻しが確定（lost）した円建ての添削・追加質問について、コーチ起因かを判定します。コーチ起因なら floor(報酬額 × 引戻し額 ÷ 支払額) を相殺台帳に積みます（手数料は含めません）。判定から7日間と、異議の回答待ちの間は差し引きません。代金が戻った（won）ときは自動で取り消します。</p>
    {error ? <p role="alert" className="text-red-400">{error}</p> : null}
    {message ? <p role="status">{message}</p> : null}
    {disputes.length === 0 ? <p className="text-sm">チャージバックの記録はありません</p> : null}
    <ul className="space-y-3">{disputes.map(d => {
      const history = determinations.filter(x => x.dispute_id === d.dispute_id);
      const active = history.find(x => !x.reversed_at);
      return <li key={d.dispute_id} className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
        <p>{amountLabel(d)} · {disputeStatusLabels[d.status] ?? d.status} · {formatDateTime(d.created_at)}</p>
        <p className="break-all text-xs">{d.dispute_id} · {d.payment_intent_id}</p>
        <Button disabled={pending} onClick={() => void exportEvidence(d)}>証拠の記録を取り出す（返却・閲覧・支払い）</Button>
        {history.map(x => <div key={x.id} className="space-y-1 rounded-lg border border-white/15 p-2">
          <p>{x.responsible ? "コーチ起因" : "コーチ起因でない"} · {stateLabels[x.state]} · 判定時の引戻し額 {formatYen(x.dispute_yen)}（現在 {amountLabel(d)}）· 差引き額 {formatYen(x.offset_yen)}</p>
          <p>判断理由：{x.reason}</p>
          <p className="break-all text-xs">コーチ：{x.coach_id ?? "退会済み"} · {formatDateTime(x.created_at)}{x.hold_until && x.state === "hold" ? ` · ${formatDateTime(x.hold_until)}まで猶予` : ""}</p>
          {x.objection ? <p>異議：{x.objection}</p> : null}
          {x.resolution ? <p>回答：{x.resolution}</p> : null}
          {x.reversed_at ? <p>取消：{x.reversal_reason === "dispute_won" ? "代金が戻ったため自動" : x.reversal_reason}（{formatDateTime(x.reversed_at)}）</p> : null}
          {x === active ? <div className="space-y-1">
            {x.state === "objection" ? <>
              <label className="block">異議への回答（判定を維持する理由）<Input className="mt-1" charLimit={1000} value={texts[`resolve-objection:${x.id}`] ?? ""} onChange={e => setTexts(o => ({ ...o, [`resolve-objection:${x.id}`]: e.target.value }))} /></label>
              <Button disabled={pending || !(texts[`resolve-objection:${x.id}`] ?? "").trim()} onClickCapture={validateLength} onClick={() => void answer(x, "resolve-objection")}>判定を維持して差引きを再開</Button>
            </> : null}
            <label className="block">取消の理由<Input className="mt-1" charLimit={1000} value={texts[`reverse:${x.id}`] ?? ""} onChange={e => setTexts(o => ({ ...o, [`reverse:${x.id}`]: e.target.value }))} /></label>
            <Button disabled={pending || !(texts[`reverse:${x.id}`] ?? "").trim()} onClickCapture={validateLength} onClick={() => void answer(x, "reverse")}>判定を取り消す</Button>
          </div> : null}
        </div>)}
        {!active && d.status === "lost" && d.currency.toUpperCase() === "JPY" ? <div className="space-y-1">
          <fieldset><legend>コーチ起因か（必須）</legend>
            <label className="block"><input type="radio" name={`responsible-${d.dispute_id}`} checked={responsible[d.dispute_id] === "yes"} onChange={() => setResponsible(o => ({ ...o, [d.dispute_id]: "yes" }))} /> コーチ起因（報酬を差し引く）</label>
            <label className="block"><input type="radio" name={`responsible-${d.dispute_id}`} checked={responsible[d.dispute_id] === "no"} onChange={() => setResponsible(o => ({ ...o, [d.dispute_id]: "no" }))} /> コーチ起因でない（差し引かない）</label>
          </fieldset>
          <label className="block">判断理由（コーチに通知します）<Input className="mt-1" charLimit={1000} value={texts[`d:${d.dispute_id}`] ?? ""} onChange={e => setTexts(o => ({ ...o, [`d:${d.dispute_id}`]: e.target.value }))} /></label>
          <Button disabled={pending || !responsible[d.dispute_id] || !(texts[`d:${d.dispute_id}`] ?? "").trim()} onClickCapture={validateLength} onClick={() => void determine(d)}>判定を記録する</Button>
        </div> : null}
      </li>;
    })}</ul>
  </section>;
}
