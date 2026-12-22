import { L } from "@/lib/i18n";

export type VideoUploadStatus = "idle" | "uploading" | "processing" | "complete" | "failed";

// 申込みフォームの動画取り込み中表示。スタンダードとプレミアムで同じ形にする：
// プレビュー＋ファイル名（呼び出し側）の下に、小さいラベル＋細い進捗バー1本。
export function VideoUploadState({
  status,
  percent: rawPercent,
  onRetry,
  disabled,
  testId,
  errorText,
}: {
  status: VideoUploadStatus;
  percent: number;
  onRetry?: () => void;
  disabled?: boolean;
  testId?: string;
  // 失敗した理由（サーバー拒否など）。汎用の失敗表示だけにせず、その場に出す（本体 #2280）。
  errorText?: string | null;
}) {
  const percent = Math.min(99, Math.round(rawPercent));
  const label = status === "idle"
    ? L("アップロード待ち")
    : status === "uploading"
      ? L("動画を読み込んでいます")
      : status === "processing"
        ? L("取り込み中")
        : status === "complete"
          ? L("アップロード完了")
          : L("アップロードに失敗しました");
  return (
    <div className="space-y-1" data-testid={testId}>
      <div className="flex items-center justify-between gap-2">
        <p role="status" className={`text-xs ${status === "failed" ? "text-red-300" : "text-slate-300"}`}>{label}</p>
        {status === "failed" && onRetry ? (
          <button type="button" className="shrink-0 text-xs text-blue-300 underline" disabled={disabled} onClick={onRetry}>{L("再試行")}</button>
        ) : null}
      </div>
      {status === "failed" && errorText && errorText !== label ? (
        <p role="alert" className="text-sm text-red-400">{errorText}</p>
      ) : null}
      {status === "uploading" ? (
        <div
          className="h-1.5 overflow-hidden rounded-full bg-white/12"
          role="progressbar"
          aria-label={label}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
          aria-valuetext={L("{shown}パーセント", { shown: percent })}
        >
          <div className="h-full rounded-full bg-blue-600 transition-[width] duration-150 ease-out" style={{ width: `${percent}%` }} />
        </div>
      ) : null}
      {status === "processing" ? (
        <div className="upload-indeterminate-track h-1.5 overflow-hidden rounded-full bg-white/12" role="progressbar" aria-label={label}>
          <div className="upload-indeterminate h-full rounded-full bg-blue-600" />
        </div>
      ) : null}
    </div>
  );
}
