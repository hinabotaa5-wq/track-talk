"use client";

import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { HealthDetectionsAdmin } from "@/components/health-detections";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";
import { useCallback, useEffect, useState } from "react";

// A14 (CM-08): 健康情報審査キュー。表示するのはマスキング後テキストだけ。
// 判断は運営のみ。停止・返金は返金要求の記録までで、実行は返金経路 (A12)。

export type HealthReviewItem = {
  id: string;
  source_kind: string;
  source_id: string;
  order_id?: string | null;
  author_id: string;
  level: "red" | "yellow";
  red_count: number;
  yellow_count: number;
  masked_text: string;
  status: string;
  refund_state: string;
  uploaded_at: string;
  review_deadline_at: string;
  review_expired: boolean;
  auto_refund_due: boolean;
  decision?: string | null;
};

const levelLabels: Record<string, string> = { red: "赤", yellow: "黄" };
const statusLabels: Record<string, string> = {
  quarantined: "審査待ち",
  released_masked: "マスキング後で共有",
  released_as_is: "そのまま共有",
  stop_and_refund: "停止・返金要求",
  deleted: "削除済み",
};
const sourceLabels: Record<string, string> = {
  review_request: "添削依頼",
  coaching_message: "チャット",
  us_checkout: "米国申込",
  clarification: "確認・差し戻し",
};

export function HealthReviewList({
  items,
  onDecide,
  onPurge,
}: {
  items: HealthReviewItem[];
  onDecide?: (item: HealthReviewItem, decision: string) => void;
  onPurge?: (item: HealthReviewItem) => void;
}) {
  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">{L("審査待ちはありません。")}</p>;
  }
  return (
    <div className="space-y-3">
      {items.map((item) => (
        <div key={item.id} className="rounded-lg border p-3 text-sm">
          <div className="flex flex-wrap gap-x-3 gap-y-1">
            <span className="font-medium">
              {L("{v0}（赤{v1}・黄{v2}）", { v0: L(levelLabels[item.level] ?? item.level), v1: item.red_count, v2: item.yellow_count })}
            </span>
            <span>{L(sourceLabels[item.source_kind] ?? item.source_kind)}</span>
            <span>{L(statusLabels[item.status] ?? item.status)}</span>
            <span>{L("投稿")} {formatDateTime(item.uploaded_at)}</span>
            <span>{L("審査期限")} {formatDateTime(item.review_deadline_at)}</span>
            {item.review_expired ? <span>{L("期限超過")}</span> : null}
            {item.auto_refund_due ? <span>{L("自動返金対象")}</span> : null}
            {item.refund_state === "requested" ? <span>{L("返金要求済み")}</span> : null}
          </div>
          <p className="mt-2 whitespace-pre-wrap break-words">{item.masked_text}</p>
          {onDecide && item.status === "quarantined" ? (
            <div className="mt-2 flex flex-wrap gap-2">
              <Button onClick={() => onDecide(item, "release_masked")}>
                {L("マスキング後で共有")}
              </Button>
              <Button variant="secondary" onClick={() => onDecide(item, "release_as_is")}>
                {L("そのまま共有")}
              </Button>
              <Button variant="secondary" onClick={() => onDecide(item, "stop_and_refund")}>
                {L("停止・返金要求")}
              </Button>
            </div>
          ) : null}
          {onPurge && item.status !== "deleted" ? (
            <div className="mt-2">
              <Button variant="ghost" onClick={() => onPurge(item)}>
                {L("マスキング後テキストも削除")}
              </Button>
            </div>
          ) : null}
        </div>
      ))}
    </div>
  );
}

export function HealthReviewAdmin({ token }: { token: string }) {
  const [items, setItems] = useState<HealthReviewItem[] | null>(null);
  const [error, setError] = useState("");
  // 検知一覧の「表示停止の欄へ」で選んだ依頼ID。表示停止の欄に入れるだけで、停止は運営が押す。
  const [holdTarget, setHoldTarget] = useState("");
  const load = useCallback(async () => {
    const data = await apiFetch<{ items: HealthReviewItem[] }>(
      "/v1/admin/coaching/health-review",
      { token },
    );
    setItems(data.items);
  }, [token]);
  useEffect(() => {
    let cancelled = false;
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 初回取得で一覧を入れるため
    load().catch((err) => {
      if (!cancelled) {
        setError(err instanceof ApiRequestError ? err.message : "読み込めませんでした");
      }
    });
    return () => {
      cancelled = true;
    };
  }, [load]);

  async function decide(item: HealthReviewItem, decision: string) {
    setError("");
    try {
      await apiFetch(`/v1/admin/coaching/health-review/${item.id}/decide`, {
        token,
        method: "POST",
        body: JSON.stringify({ decision }),
      });
      await load();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "判断を記録できませんでした");
    }
  }

  async function purge(item: HealthReviewItem) {
    setError("");
    try {
      await apiFetch(`/v1/admin/coaching/health-review/${item.id}`, {
        token,
        method: "DELETE",
      });
      await load();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : "削除できませんでした");
    }
  }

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
      <p className="text-sm text-muted-foreground">
        {L("原文は保存されていません。マスキング後の内容だけを表示します。審査中はコーチへの通知と翻訳を止めています。")}
      </p>
      {error ? <p className="text-sm text-destructive">{error}</p> : null}
      {items === null ? (
        <p className="text-sm text-muted-foreground">{L("読み込み中…")}</p>
      ) : (
        <HealthReviewList items={items} onDecide={decide} onPurge={purge} />
      )}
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
