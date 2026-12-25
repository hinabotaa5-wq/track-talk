import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

// #1891: 申込み確認前の健康情報チェック。保存なしで欄ごとの検知語句を返す。
export type HealthDetection = { field: string; terms: string[] };
export type HealthCheckField = { field: string; text: string };

export async function checkHealthText(
  token: string | null,
  fields: HealthCheckField[],
): Promise<HealthDetection[]> {
  if (!token) return [];
  const data = await apiFetch<{ detections: HealthDetection[] }>("/v1/coaching/health-check", {
    method: "POST",
    token,
    body: JSON.stringify({ fields: fields.filter((f) => f.text.trim() !== "") }),
  });
  return data.detections ?? [];
}

const fieldLabels: Record<string, string> = {
  note: "この動画について見てほしいこと",
  question: "相談内容",
  subject_description: "動画の中でどの選手か",
  focus_note: "意識していること",
  pb: "自己ベスト",
  goal_time: "目標タイム",
  wind_speed: "風速",
  body_condition: "体のコンディション",
  title: "テーマ名",
  race_time: "レースタイム",
};

export function healthFieldLabel(field: string): string {
  const current = field.match(/^videos\.(\d+)\.(.+)$/);
  if (current) return L("動画{n}の{label}", { n: Number(current[1]) + 1, label: L(fieldLabels[current[2]] ?? "この動画について見てほしいこと") });
  const group = field.match(/^groups\.(\d+)\.(.+)$/);
  if (group) {
    const rest = group[2];
    const video = rest.match(/^videos\.(\d+)\.(.+)$/);
    if (video) {
      return L("グループ{group}・動画{video}の{label}", {
        group: Number(group[1]) + 1,
        video: Number(video[1]) + 1,
        label: L(fieldLabels[video[2]] ?? video[2]),
      });
    }
    const label = rest === "focus_note" ? "グループの説明" : (fieldLabels[rest] ?? rest);
    return L("グループ{group}の{label}", { group: Number(group[1]) + 1, label: L(label) });
  }
  return L(fieldLabels[field] ?? field);
}

export function healthDetectionText(detection: HealthDetection): string {
  return L("医療情報は書かないでください。修正してください。（{field}：「{terms}」）", {
    field: healthFieldLabel(detection.field),
    terms: detection.terms.join(", "),
  });
}
