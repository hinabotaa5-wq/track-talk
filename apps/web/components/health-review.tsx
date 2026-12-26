"use client";

import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { HealthDetectionsAdmin } from "@/components/health-detections";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";
import { useState } from "react";

export function HealthReviewAdmin({ token }: { token: string }) {
  // 検知一覧の「表示停止の欄へ」で選んだ依頼ID。表示停止の欄に入れるだけで、停止は運営が押す。
  const [holdTarget, setHoldTarget] = useState("");
  return (
    <div className="space-y-3">
      <h1 className="text-lg font-semibold">{L("健康情報の審査")}</h1>
      <HealthHoldPanel key={holdTarget} token={token} initialId={holdTarget} />
      <HealthDetectionsAdmin
        token={token}
        onHold={(requestId) => {
          setHoldTarget(requestId);
          if (typeof window !== "undefined") window.scrollTo?.({ top: 0, behavior: "smooth" });
        }}
      />
    </div>
  );
}

type HoldState = {
  request_id: string;
  status: string;
  plan: string;
  assigned: boolean;
  due_at: string;
  resubmit_by: string | null;
  clarification_deadline: string | null;
  held: boolean;
  held_at: string | null;
  reason_code: string | null;
  masked: boolean;
  masked_at: string | null;
};

function HealthHoldPanel({ token, initialId = "" }: { token: string; initialId?: string }) {
  const confirm = useConfirm();
  const [id, setId] = useState(initialId);
  const [state, setState] = useState<HoldState | null>(null);
  const [reason, setReason] = useState("detection_leak");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");

  async function run(action?: "hold" | "mask" | "release") {
    const requestID = state?.request_id ?? id.trim();
    if (action === "mask" && !(await confirm({
      title: L("マスキングする"),
      body: L("依頼 {id} の記入内容と訳文を削除します。元に戻せません。", { id: requestID }),
      confirmLabel: L("マスキングする"),
    }))) return;
    setBusy(true);
    setFailure("");
    setMessage("");
    const path = "/v1/admin/coaching/health-hold";
    try {
      const next = action
        ? await apiFetch<HoldState>(path, {
            token, method: "POST",
            body: JSON.stringify({ request_id: requestID, action, reason_code: action === "hold" ? reason : undefined }),
          })
        : await apiFetch<HoldState>(path + "/" + encodeURIComponent(requestID), { token });
      setState(next);
      if (action) setMessage(L("依頼の状態を更新しました。"));
    } catch (err) {
      setState(null);
      setFailure(err instanceof ApiRequestError ? err.message : L("操作に失敗しました。状態を再取得してください。"));
    } finally {
      setBusy(false);
    }
  }

  const deadline = state?.status === "needs_info" ? state.resubmit_by
    : state?.status === "clarifying" ? state.clarification_deadline
    : state && ["awaiting_payment", "queued", "offered", "in_review"].includes(state.status) ? state.due_at : null;
  return (
    <section className="space-y-3 rounded-lg border p-4 text-sm">
      <h2 className="font-semibold">{L("依頼の表示停止")}</h2>
      <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
        <label className="grid flex-1 gap-1">{L("添削依頼ID")}
          <input className="rounded border bg-transparent p-2" required disabled={busy} value={id}
            onChange={(event) => { setId(event.target.value); setState(null); setFailure(""); setMessage(""); }} />
        </label>
        <Button type="submit" disabled={busy || !id.trim()}>{L("状態を取得")}</Button>
      </form>
      {state ? (
        <>
          <div className="space-y-1 break-words">
            <p>{state.request_id} · {state.plan} · {state.status} · {state.assigned ? L("割当済み") : L("未割当")}</p>
            {deadline ? <p>{L("期限 {date}", { date: formatDateTime(deadline) })}</p> : null}
            <p>{state.held_at ? <>{L("表示停止中")} · {formatDateTime(state.held_at)} · {state.reason_code}</> : L("表示停止なし")}</p>
            <p>{state.masked ? L("マスキング済み") : L("マスキング未実施")} {state.masked_at && formatDateTime(state.masked_at)}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {!state.held ? (
              <>
                <select aria-label={L("表示停止の理由")} className="rounded border p-2 text-black" disabled={busy} value={reason} onChange={(event) => setReason(event.target.value)}>
                  <option value="detection_leak">{L("検知漏れ")}</option>
                  <option value="athlete_request">{L("選手の依頼による対応")}</option>
                  <option value="operator_judgment">{L("運営判断")}</option>
                </select>
                <Button disabled={busy} onClick={() => run("hold")}>{L("表示を停止")}</Button>
              </>
            ) : (
              <>
                <Button disabled={busy} onClick={() => run("mask")}>{L("マスキングする")}</Button>
                <Button variant="secondary" disabled={busy} onClick={() => run("release")}>{L("表示停止を解除")}</Button>
              </>
            )}
          </div>
        </>
      ) : null}
      {message ? <p role="status">{message}</p> : null}
      {failure ? <p role="alert" className="text-destructive">{failure}</p> : null}
    </section>
  );
}
