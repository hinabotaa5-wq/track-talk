"use client";

import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";
import { useCallback, useEffect, useState } from "react";

// 健康情報検知に当たった申込み・回答の一覧。一覧には本文を出さず、「本文を表示」で1件ずつ読む（閲覧は監査記録に残る）。
// 表示停止は自動では掛からない。運営が判断して「表示停止の欄へ」から既存の表示停止を使う。

export type HealthDetection = {
  id: string;
  request_id: string;
  kind: "application" | "answer";
  source: string;
  fields: string[];
  level: "red" | "yellow";
  red_count: number;
  yellow_count: number;
  detected_at: string;
  checked: boolean;
  plan?: string;
  request_status?: string;
  held?: boolean;
  masked?: boolean;
};

type DetectionText = { field: string; text: string; detected: boolean };

const kindLabels: Record<string, string> = { application: "申込み", answer: "回答" };
const sourceLabels: Record<string, string> = {
  resubmission: "選手の再提出",
  info_request: "コーチの差し戻し",
  standard_response: "コーチの回答（スタンダード）",
  premium_response: "コーチの回答（プレミアム）",
  clarification: "コーチの補足",
};
const fieldLabels: Record<string, string> = {
  question: "相談内容",
  body: "差し戻しの質問",
  good_point: "良い点",
  drill: "ドリル",
  hitokoto: "コーチなら明日から何をするか",
  cue: "キュー",
  success_criteria: "成功の目安",
  next_video: "次に撮る動画",
  summary: "まとめ",
  clarification: "補足",
};

export function healthDetectionFieldLabel(field: string): string {
  const [head, index] = field.split(".");
  if (index !== undefined) {
    const n = Number(index);
    if (head === "fix_points") return L("改善点{n}", { n: n + 1 });
    if (head === "offer_items") return L("追加項目{n}", { n: n + 1 });
    if (head === "sections") return L("動画・グループ{n}", { n });
  }
  return fieldLabels[field] ? L(fieldLabels[field]) : field;
}

function DetectionRow({
  item,
  token,
  onCheck,
  onHold,
}: {
  item: HealthDetection;
  token: string;
  onCheck: (item: HealthDetection) => void;
  onHold?: (requestId: string) => void;
}) {
  const [texts, setTexts] = useState<DetectionText[] | null>(null);
  const [failure, setFailure] = useState("");
  async function showBody() {
    setFailure("");
    try {
      const data = await apiFetch<{ texts: DetectionText[] }>(`/v1/admin/coaching/health-detections/${item.id}`, { token });
      setTexts(data.texts);
    } catch (err) {
      setFailure(err instanceof ApiRequestError ? err.message : L("本文を読み込めませんでした"));
    }
  }
  return (
    <div className="rounded-lg border p-3 text-sm">
      <div className="flex flex-wrap gap-x-3 gap-y-1">
        <span className="font-medium">{L(kindLabels[item.kind] ?? item.kind)}</span>
        <span>{L(sourceLabels[item.source] ?? item.source)}</span>
        <span>{L(item.level === "red" ? "赤" : "黄")}</span>
        <span>{L("検知")} {formatDateTime(item.detected_at)}</span>
        {item.held ? <span>{L("表示停止中")}</span> : null}
        {item.masked ? <span>{L("マスキング済み")}</span> : null}
        {item.checked ? <span>{L("確認済み")}</span> : null}
      </div>
      <p className="mt-1 break-all text-muted-foreground">
        {L("依頼")} {item.request_id}
        {item.plan ? ` · ${item.plan}` : ""}
        {item.request_status ? ` · ${item.request_status}` : ""}
      </p>
      <p className="mt-1">
        {L("当たった欄")}: {item.fields.map(healthDetectionFieldLabel).join("、")}
      </p>
      {texts ? (
        <div className="mt-2 space-y-2" data-testid="health-detection-texts">
          {texts.length === 0 ? <p className="text-muted-foreground">{L("本文は残っていません。")}</p> : null}
          {texts.map((t) => (
            <div key={t.field} className={t.detected ? "rounded border border-destructive/60 p-2" : "rounded border p-2"}>
              <p className="text-xs text-muted-foreground">
                {healthDetectionFieldLabel(t.field)}
                {t.detected ? ` · ${L("検知")}` : ""}
              </p>
              <p className="whitespace-pre-wrap break-words">{t.text}</p>
            </div>
          ))}
        </div>
      ) : null}
      {failure ? <p role="alert" className="mt-2 text-destructive">{failure}</p> : null}
      <div className="mt-2 flex flex-wrap gap-2">
        {texts ? (
          <Button variant="secondary" onClick={() => setTexts(null)}>{L("本文を閉じる")}</Button>
        ) : (
          <Button variant="secondary" onClick={() => void showBody()}>{L("本文を表示")}</Button>
        )}
        {onHold ? (
          <Button variant="secondary" onClick={() => onHold(item.request_id)}>{L("表示停止の欄へ")}</Button>
        ) : null}
        {!item.checked ? <Button onClick={() => onCheck(item)}>{L("確認済みにする")}</Button> : null}
      </div>
    </div>
  );
}

export function HealthDetectionsAdmin({ token, onHold }: { token: string; onHold?: (requestId: string) => void }) {
  const [items, setItems] = useState<HealthDetection[] | null>(null);
  const [unchecked, setUnchecked] = useState(0);
  const [all, setAll] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    const data = await apiFetch<{ items: HealthDetection[]; unchecked?: number }>(
      `/v1/admin/coaching/health-detections${all ? "?all=1" : ""}`,
      { token },
    );
    setItems(data.items ?? []);
    setUnchecked(data.unchecked ?? 0);
  }, [token, all]);
  useEffect(() => {
    let cancelled = false;
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 初回取得・絞り込み切替で一覧を入れるため
    load().catch((err) => {
      if (!cancelled) {
        setError(err instanceof ApiRequestError ? err.message : L("読み込めませんでした"));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [load]);

  async function check(item: HealthDetection) {
    setError("");
    try {
      await apiFetch(`/v1/admin/coaching/health-detections/${item.id}/check`, { token, method: "POST" });
      await load();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("確認済みにできませんでした"));
    }
  }

  return (
    <section className="space-y-3">
      <h2 className="font-semibold">
        {L("健康情報の検知に当たった申込み・回答")}
        {unchecked > 0 ? <span className="ml-2 rounded-full bg-destructive px-2 text-xs text-white">{unchecked}</span> : null}
      </h2>
      <p className="text-sm text-muted-foreground">
        {L("一覧に本文は出しません。「本文を表示」で読みます（閲覧は記録されます）。表示停止は自動では掛かりません。")}
      </p>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={all} onChange={(event) => setAll(event.target.checked)} />
        {L("確認済みも表示")}
      </label>
      {error ? <p className="text-sm text-destructive">{error}</p> : null}
      {items === null ? (
        <p className="text-sm text-muted-foreground">{L("読み込み中…")}</p>
      ) : items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{L("未確認の検知はありません。")}</p>
      ) : (
        <div className="space-y-3">
          {items.map((item) => (
            <DetectionRow key={item.id} item={item} token={token} onCheck={(it) => void check(it)} onHold={onHold} />
          ))}
        </div>
      )}
    </section>
  );
}
