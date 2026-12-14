"use client";

import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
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
              <Button size="sm" onClick={() => onDecide(item, "release_masked")}>
                {L("マスキング後で共有")}
              </Button>
              <Button size="sm" variant="outline" onClick={() => onDecide(item, "release_as_is")}>
                {L("そのまま共有")}
              </Button>
              <Button size="sm" variant="outline" onClick={() => onDecide(item, "stop_and_refund")}>
                {L("停止・返金要求")}
              </Button>
            </div>
          ) : null}
          {onPurge && item.status !== "deleted" ? (
            <div className="mt-2">
              <Button size="sm" variant="ghost" onClick={() => onPurge(item)}>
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
