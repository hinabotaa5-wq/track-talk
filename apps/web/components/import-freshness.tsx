import { L, currentLocale } from "@/lib/i18n";
import { importInfo } from "@/lib/import-freshness";

export function ImportFreshness({ rows }: { rows: readonly unknown[] }) {
  const data = importInfo(rows);
  if (!data) return null;
  const date = data.data_updated_at ? new Date(data.data_updated_at) : null;
  return (
    <div className="space-y-1 text-sm text-slate-200">
      {date && Number.isFinite(date.getTime()) ? (
        <p>{L("データ最終更新: {date}", { date: date.toLocaleDateString(currentLocale() === "en" ? "en-US" : "ja-JP", { timeZone: "Asia/Tokyo", dateStyle: "long" }) })}</p>
      ) : null}
      {data.data_stale ? <p className="font-semibold">{L("更新が止まっている可能性があります。最新情報は大会の公式サイトでご確認ください。")}</p> : null}
    </div>
  );
}
