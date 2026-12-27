"use client";
import { SectionLoadStatus, useSectionList } from "./use-section-list";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime, formatYen } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import { useCallback, useState } from "react";

// チャージバック（引戻し）による報酬の差引きの判定と異議申立て（本体 #1982）。
// 判定はコーチ起因と判断されたものだけが届く。通知から7日間と、異議の回答待ちの間は差し引かない。
export type ChargebackDetermination = {
  id: string;
  dispute_yen: number;
  offset_yen: number;
  reason: string;
  created_at: string;
  hold_until: string | null;
  objection: string | null;
  objected_at: string | null;
  resolved_at: string | null;
  resolution: string | null;
  reversed_at: string | null;
  state: "hold" | "objection" | "active" | "reversed";
};

const stateLabels: Record<ChargebackDetermination["state"], string> = {
  get hold() { return L("猶予中（まだ差し引いていません）"); },
  get objection() { return L("異議の回答待ち（差し引きを止めています）"); },
  get active() { return L("差引きの対象"); },
  get reversed() { return L("取り消し済み"); },
};

export function CoachChargebackSection({ token }: { token: string | null }) {
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();

  const load = useCallback(async () => {
    if (!token) return [];
    const d = await apiFetch<{ determinations: ChargebackDetermination[] }>("/v1/coach/chargeback-determinations", { token });
    return d.determinations;
  }, [token]);
  const { items, reload, update } = useSectionList(load);

  async function object(item: ChargebackDetermination) {
    const objection = (drafts[item.id] ?? "").trim();
    if (!objection) { setError(L("異議の内容を入力してください")); return; }
    if (!acquire()) return;
    setError(""); setMessage("");
    try {
      const d = await apiFetch<{ determination: ChargebackDetermination }>(`/v1/coach/chargeback-determinations/${item.id}/objection`, { method: "POST", token, body: JSON.stringify({ objection }) });
      update((old) => old.map((x) => (x.id === item.id ? d.determination : x)));
      setMessage(L("異議を受け付けました。運営者の回答まで差し引きを止めます。"));
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("異議を送れませんでした"));
    } finally {
      release();
    }
  }

  if (!token) return null;
  if (items === undefined) return null;
  if (items === null) return <SectionLoadStatus label={L("チャージバックによる報酬の差引き")} failed reload={reload} />;
  if (items.length === 0) return null;
  return (
    <section aria-label={L("チャージバックによる報酬の差引き")} className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <h2 className="font-bold">{L("チャージバックによる報酬の差引き")}</h2>
      <p className="text-sm text-slate-300">{L("カード会社による代金の引戻しが確定し、運営者がコーチ起因と判断したものです。手数料は差し引きません。異議があれば申し立ててください。")}</p>
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {message ? <p role="status" className="text-sm">{message}</p> : null}
      <ul className="space-y-3">
        {items.map((item) => (
          <li key={item.id} className="space-y-2 rounded-xl border border-white/20 bg-white/5 p-3 text-sm">
            <p>{L("引戻し額 {v0} · 差引き額 {v1}", { v0: formatYen(item.dispute_yen), v1: formatYen(item.offset_yen) })}</p>
            <p><span className="inline-flex rounded-full border border-white/25 bg-white/10 px-2.5 py-0.5 text-xs font-semibold">{stateLabels[item.state]}</span></p>
            <p>{L("判断理由：{v0}", { v0: item.reason })}</p>
            <p className="text-xs text-slate-300">{L("判断日時：{v0}", { v0: formatDateTime(item.created_at) })}{item.state === "hold" && item.hold_until ? " · " + L("{v0}まで差し引きません", { v0: formatDateTime(item.hold_until) }) : ""}</p>
            {item.objection ? <p>{L("あなたの異議：{v0}", { v0: item.objection })}</p> : null}
            {item.resolution && item.state !== "reversed" ? <p>{L("運営者の回答：{v0}", { v0: item.resolution })}</p> : null}
            {item.state === "reversed" ? <p>{L("差引きは取り消しました。差し引いた分は次の支払いで戻します。")}</p> : null}
            {!item.objection && item.state !== "reversed" ? (
              <div className="space-y-2">
                <label className="block">{L("異議の内容（1000文字以内）")}
                  <Textarea className="mt-1" charLimit={1000} value={drafts[item.id] ?? ""} onChange={(e) => setDrafts((old) => ({ ...old, [item.id]: e.target.value }))} />
                </label>
                <Button disabled={pending || !(drafts[item.id] ?? "").trim()} onClickCapture={validateLength} onClick={() => void object(item)}>{L("異議を申し立てる")}</Button>
              </div>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
